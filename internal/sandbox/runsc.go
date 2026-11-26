package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// RunscConfig configures the gVisor backend.
type RunscConfig struct {
	Binary  string // path to runsc
	DataDir string // bundles/, snapshots/, state/ and logs/ live here
	// Network is runsc's --network flag. "none" gives the sandbox loopback
	// only, which is the safe default until the egress proxy exists.
	Network  string
	Platform string // runsc --platform; systrap needs no KVM
}

// Runsc runs sandboxes with gVisor by calling the runsc binary directly.
//
// Sandbox state is kept in memory, so a node-agent restart forgets running
// sandboxes. Rebuilding it from `runsc list` is not implemented yet.
type Runsc struct {
	cfg RunscConfig

	mu        sync.Mutex
	sandboxes map[string]Sandbox
}

func NewRunsc(cfg RunscConfig) (*Runsc, error) {
	if cfg.Binary == "" {
		cfg.Binary = "runsc"
	}
	if cfg.Network == "" {
		cfg.Network = "none"
	}
	if cfg.Platform == "" {
		cfg.Platform = "systrap"
	}
	if _, err := exec.LookPath(cfg.Binary); err != nil {
		return nil, fmt.Errorf("runsc not found: %w", err)
	}
	for _, d := range []string{"bundles", "snapshots", "state", "logs"} {
		if err := os.MkdirAll(filepath.Join(cfg.DataDir, d), 0o700); err != nil {
			return nil, err
		}
	}
	return &Runsc{cfg: cfg, sandboxes: map[string]Sandbox{}}, nil
}

func (r *Runsc) bundleDir(id string) string { return filepath.Join(r.cfg.DataDir, "bundles", id) }
func (r *Runsc) snapDir(id string) string   { return filepath.Join(r.cfg.DataDir, "snapshots", id) }

// cmd builds a runsc invocation with the global flags every call needs.
func (r *Runsc) cmd(ctx context.Context, args ...string) *exec.Cmd {
	global := []string{
		"--root=" + filepath.Join(r.cfg.DataDir, "state"),
		"--network=" + r.cfg.Network,
		"--platform=" + r.cfg.Platform,
		// Rootfs writes go to an in-memory overlay that is saved with the
		// checkpoint, so memory and files stay consistent across restore.
		"--overlay2=root:memory",
	}
	return exec.CommandContext(ctx, r.cfg.Binary, append(global, args...)...)
}

func (r *Runsc) run(ctx context.Context, args ...string) error {
	var stderr bytes.Buffer
	c := r.cmd(ctx, args...)
	c.Stderr = &stderr
	if err := c.Run(); err != nil {
		return fmt.Errorf("runsc %s: %w: %s", args[0], err, bytes.TrimSpace(stderr.Bytes()))
	}
	return nil
}

// start runs a detached runsc command (run or restore) with the sandbox's
// output going to its log file.
//
// Both stdout and stderr must be real files. The detached sandbox inherits
// them, so a pipe here would keep Run waiting for as long as the sandbox lives.
func (r *Runsc) start(ctx context.Context, id string, args ...string) error {
	logPath := filepath.Join(r.cfg.DataDir, "logs", id+".log")
	logf, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	start, _ := logf.Seek(0, io.SeekEnd)
	c := r.cmd(ctx, args...)
	c.Stdout, c.Stderr = logf, logf
	if err := c.Run(); err != nil {
		tail := make([]byte, 2048)
		n, _ := logf.ReadAt(tail, start)
		return fmt.Errorf("runsc %s: %w: %s", args[0], err, bytes.TrimSpace(tail[:n]))
	}
	return nil
}

func (r *Runsc) writeBundle(spec Spec) (string, error) {
	cfg, err := OCIConfig(spec)
	if err != nil {
		return "", err
	}
	dir := r.bundleDir(spec.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// spec.json keeps the original request so a checkpoint can record it.
	raw, _ := json.Marshal(spec)
	if err := os.WriteFile(filepath.Join(dir, "spec.json"), raw, 0o600); err != nil {
		return "", err
	}
	return dir, os.WriteFile(filepath.Join(dir, "config.json"), cfg, 0o600)
}

func (r *Runsc) Create(ctx context.Context, spec Spec) (Sandbox, error) {
	r.mu.Lock()
	_, exists := r.sandboxes[spec.ID]
	r.mu.Unlock()
	if exists || r.clashes(spec.ID) {
		return Sandbox{}, ErrAlreadyExists
	}
	bundle, err := r.writeBundle(spec)
	if err != nil {
		return Sandbox{}, err
	}
	if err := r.start(ctx, spec.ID, "run", "--bundle="+bundle, "--detach", spec.ID); err != nil {
		os.RemoveAll(bundle)
		return Sandbox{}, err
	}
	return r.track(spec.ID), nil
}

// clashes reports whether id and an existing sandbox ID are prefixes of one
// another. runsc resolves IDs by prefix, so such a pair would be ambiguous.
func (r *Runsc) clashes(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for other := range r.sandboxes {
		if other != id && (strings.HasPrefix(other, id) || strings.HasPrefix(id, other)) {
			return true
		}
	}
	return false
}

func (r *Runsc) track(id string) Sandbox {
	sb := Sandbox{ID: id, State: StateRunning, CreatedAt: time.Now()}
	r.mu.Lock()
	r.sandboxes[id] = sb
	r.mu.Unlock()
	return sb
}

func (r *Runsc) running(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	sb, ok := r.sandboxes[id]
	return ok && sb.State == StateRunning
}

func (r *Runsc) Exec(ctx context.Context, id string, req ExecRequest) (ExecResult, error) {
	if !r.running(id) {
		return ExecResult{}, ErrNotFound
	}
	if len(req.Args) == 0 {
		return ExecResult{}, errors.New("args are required")
	}
	args := []string{"exec"}
	if req.Cwd != "" {
		args = append(args, "--cwd="+req.Cwd)
	}
	args = append(args, id)
	args = append(args, req.Args...)

	var stdout, stderr bytes.Buffer
	c := r.cmd(ctx, args...)
	c.Stdout, c.Stderr = &stdout, &stderr
	err := c.Run()
	res := ExecResult{Stdout: stdout.String(), Stderr: stderr.String()}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
		return res, nil
	}
	return res, err
}

// snapshotMeta is stored next to the checkpoint image so Restore can rebuild
// the bundle the snapshot was taken with.
type snapshotMeta struct {
	Snapshot Snapshot `json:"snapshot"`
	Spec     Spec     `json:"spec"`
}

func (r *Runsc) Checkpoint(ctx context.Context, id string, opts CheckpointOptions) (Snapshot, error) {
	if !r.running(id) {
		return Snapshot{}, ErrNotFound
	}
	// The spec is recovered from the bundle so the snapshot is self-describing.
	spec, err := r.specFromBundle(id)
	if err != nil {
		return Snapshot{}, err
	}

	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{ID: hex.EncodeToString(buf), SandboxID: id, CreatedAt: time.Now()}
	snap.Path = r.snapDir(snap.ID)
	image := filepath.Join(snap.Path, "image")
	if err := os.MkdirAll(image, 0o700); err != nil {
		return Snapshot{}, err
	}

	args := []string{"checkpoint", "--image-path=" + image}
	if opts.LeaveRunning {
		args = append(args, "--leave-running")
	}
	if err := r.run(ctx, append(args, id)...); err != nil {
		os.RemoveAll(snap.Path)
		return Snapshot{}, err
	}
	snap.SizeBytes = dirSize(image)

	meta, _ := json.Marshal(snapshotMeta{Snapshot: snap, Spec: spec})
	if err := os.WriteFile(filepath.Join(snap.Path, "meta.json"), meta, 0o600); err != nil {
		return Snapshot{}, err
	}

	if !opts.LeaveRunning {
		// The sandbox process is gone; drop runsc's record of it and free the ID.
		_ = r.run(ctx, "delete", "--force", id)
		r.mu.Lock()
		sb := r.sandboxes[id]
		sb.State = StateHibernated
		r.sandboxes[id] = sb
		r.mu.Unlock()
	}
	return snap, nil
}

func (r *Runsc) specFromBundle(id string) (Spec, error) {
	raw, err := os.ReadFile(filepath.Join(r.bundleDir(id), "spec.json"))
	if err != nil {
		return Spec{}, err
	}
	var spec Spec
	return spec, json.Unmarshal(raw, &spec)
}

func (r *Runsc) Restore(ctx context.Context, snapshotID, newID string) (Sandbox, error) {
	if !ValidID(snapshotID) {
		return Sandbox{}, ErrNotFound
	}
	raw, err := os.ReadFile(filepath.Join(r.snapDir(snapshotID), "meta.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return Sandbox{}, ErrNotFound
	} else if err != nil {
		return Sandbox{}, err
	}
	var meta snapshotMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return Sandbox{}, err
	}
	if r.running(newID) || r.clashes(newID) {
		return Sandbox{}, ErrAlreadyExists
	}

	spec := meta.Spec
	spec.ID = newID
	bundle, err := r.writeBundle(spec)
	if err != nil {
		return Sandbox{}, err
	}
	image := filepath.Join(r.snapDir(snapshotID), "image")
	if err := r.start(ctx, newID, "restore", "--image-path="+image, "--bundle="+bundle, "--detach", newID); err != nil {
		return Sandbox{}, err
	}
	return r.track(newID), nil
}

func (r *Runsc) Destroy(ctx context.Context, id string) error {
	r.mu.Lock()
	sb, ok := r.sandboxes[id]
	r.mu.Unlock()
	if !ok {
		return ErrNotFound
	}
	if sb.State == StateRunning {
		_ = r.run(ctx, "kill", id, "KILL")
		// delete can report an error after it has removed the container, for
		// example when it cannot remove a cgroup directory that sibling
		// sandboxes still use. Only fail if the container is still there.
		if err := r.run(ctx, "delete", "--force", id); err != nil && r.run(ctx, "state", id) == nil {
			return err
		}
	}
	os.RemoveAll(r.bundleDir(id))
	r.mu.Lock()
	delete(r.sandboxes, id)
	r.mu.Unlock()
	return nil
}

func (r *Runsc) List(context.Context) ([]Sandbox, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Sandbox, 0, len(r.sandboxes))
	for _, sb := range r.sandboxes {
		out = append(out, sb)
	}
	return out, nil
}

func dirSize(dir string) int64 {
	var n int64
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}
