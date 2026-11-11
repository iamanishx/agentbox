package sandbox

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Fake is an in-memory Backend for tests and for running the node-agent on a
// laptop without runsc. Exec echoes its arguments instead of running them.
type Fake struct {
	mu        sync.Mutex
	sandboxes map[string]Sandbox
	snapshots map[string]Snapshot
	seq       int
}

func NewFake() *Fake {
	return &Fake{sandboxes: map[string]Sandbox{}, snapshots: map[string]Snapshot{}}
}

func (f *Fake) Create(_ context.Context, spec Spec) (Sandbox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.sandboxes[spec.ID]; ok {
		return Sandbox{}, ErrAlreadyExists
	}
	sb := Sandbox{ID: spec.ID, State: StateRunning, CreatedAt: time.Now()}
	f.sandboxes[spec.ID] = sb
	return sb, nil
}

func (f *Fake) Exec(_ context.Context, id string, req ExecRequest) (ExecResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sb, ok := f.sandboxes[id]
	if !ok || sb.State != StateRunning {
		return ExecResult{}, ErrNotFound
	}
	return ExecResult{Stdout: strings.Join(req.Args, " ") + "\n"}, nil
}

func (f *Fake) Checkpoint(_ context.Context, id string, opts CheckpointOptions) (Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sb, ok := f.sandboxes[id]
	if !ok || sb.State != StateRunning {
		return Snapshot{}, ErrNotFound
	}
	f.seq++
	snap := Snapshot{
		ID:        fmt.Sprintf("snap-%d", f.seq),
		SandboxID: id,
		Path:      "/fake/" + id,
		CreatedAt: time.Now(),
	}
	f.snapshots[snap.ID] = snap
	if !opts.LeaveRunning {
		sb.State = StateHibernated
		f.sandboxes[id] = sb
	}
	return snap, nil
}

func (f *Fake) Restore(_ context.Context, snapshotID, newID string) (Sandbox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.snapshots[snapshotID]; !ok {
		return Sandbox{}, ErrNotFound
	}
	if sb, ok := f.sandboxes[newID]; ok && sb.State == StateRunning {
		return Sandbox{}, ErrAlreadyExists
	}
	sb := Sandbox{ID: newID, State: StateRunning, CreatedAt: time.Now()}
	f.sandboxes[newID] = sb
	return sb, nil
}

func (f *Fake) Destroy(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.sandboxes[id]; !ok {
		return ErrNotFound
	}
	delete(f.sandboxes, id)
	return nil
}

func (f *Fake) List(_ context.Context) ([]Sandbox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Sandbox, 0, len(f.sandboxes))
	for _, sb := range f.sandboxes {
		out = append(out, sb)
	}
	return out, nil
}
