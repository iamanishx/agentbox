// Package sandbox defines the contract every sandbox runtime must satisfy.
//
// The node-agent only talks to this interface, so the isolation technology
// can change per node or per cloud: gVisor (runsc) today, Firecracker or a
// managed service (e.g. Lambda MicroVMs) later.
package sandbox

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound      = errors.New("sandbox not found")
	ErrAlreadyExists = errors.New("sandbox already exists")
)

type State string

const (
	StateRunning    State = "running"
	StateHibernated State = "hibernated" // checkpointed to disk, no RAM in use
)

// Spec describes a sandbox to create.
type Spec struct {
	ID string `json:"id"`
	// Rootfs is a directory holding an unpacked image. It is shared read-only
	// between sandboxes; each sandbox's writes go to its own overlay.
	Rootfs string            `json:"rootfs"`
	Args   []string          `json:"args"` // init process
	Env    map[string]string `json:"env,omitempty"`
	Cwd    string            `json:"cwd,omitempty"`

	MemoryMB  int64 `json:"memory_mb,omitempty"`  // hard limit
	CPUMillis int64 `json:"cpu_millis,omitempty"` // 1000 = one core
	PidsLimit int64 `json:"pids_limit,omitempty"`
}

// ApplyDefaults fills in limits the caller left unset. The defaults assume an
// agent loop plus a headless browser in each sandbox.
func (s *Spec) ApplyDefaults() {
	if s.MemoryMB == 0 {
		s.MemoryMB = 2048
	}
	if s.CPUMillis == 0 {
		s.CPUMillis = 2000
	}
	if s.PidsLimit == 0 {
		s.PidsLimit = 1024
	}
}

type Sandbox struct {
	ID        string    `json:"id"`
	State     State     `json:"state"`
	CreatedAt time.Time `json:"created_at"`
}

type ExecRequest struct {
	Args []string `json:"args"`
	Cwd  string   `json:"cwd,omitempty"`
}

type ExecResult struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	ExitCode int    `json:"exit_code"`
}

// Snapshot points at a checkpoint image on this node's disk.
type Snapshot struct {
	ID        string    `json:"id"`
	SandboxID string    `json:"sandbox_id"` // sandbox it was taken from
	Path      string    `json:"path"`
	SizeBytes int64     `json:"size_bytes"`
	CreatedAt time.Time `json:"created_at"`
}

type CheckpointOptions struct {
	// LeaveRunning keeps the sandbox alive after the checkpoint. Use it to
	// build a template snapshot; leave it false to hibernate.
	LeaveRunning bool `json:"leave_running"`
}

type Backend interface {
	Create(ctx context.Context, spec Spec) (Sandbox, error)
	Exec(ctx context.Context, id string, req ExecRequest) (ExecResult, error)
	Checkpoint(ctx context.Context, id string, opts CheckpointOptions) (Snapshot, error)
	// Restore starts a sandbox from a snapshot. newID may equal the original
	// sandbox ID (resume from hibernation) or differ (clone from a template).
	Restore(ctx context.Context, snapshotID, newID string) (Sandbox, error)
	Destroy(ctx context.Context, id string) error
	List(ctx context.Context) ([]Sandbox, error)
}
