package sandbox

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
)

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// ValidID reports whether id is safe to use as a sandbox or snapshot ID.
// IDs end up in file paths and command lines, so the set is deliberately small.
func ValidID(id string) bool { return idRe.MatchString(id) }

// OCIConfig renders the OCI runtime config.json for a sandbox.
func OCIConfig(spec Spec) ([]byte, error) {
	if !ValidID(spec.ID) {
		return nil, fmt.Errorf("invalid sandbox id %q", spec.ID)
	}
	if spec.Rootfs == "" || len(spec.Args) == 0 {
		return nil, fmt.Errorf("rootfs and args are required")
	}

	env := []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"}
	keys := make([]string, 0, len(spec.Env))
	for k := range spec.Env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		env = append(env, k+"="+spec.Env[k])
	}
	cwd := spec.Cwd
	if cwd == "" {
		cwd = "/"
	}

	resources := map[string]any{}
	if spec.MemoryMB > 0 {
		resources["memory"] = map[string]any{"limit": spec.MemoryMB << 20}
	}
	if spec.CPUMillis > 0 {
		const period = 100000
		resources["cpu"] = map[string]any{"quota": spec.CPUMillis * period / 1000, "period": period}
	}
	if spec.PidsLimit > 0 {
		resources["pids"] = map[string]any{"limit": spec.PidsLimit}
	}

	cfg := map[string]any{
		"ociVersion": "1.0.2",
		"hostname":   spec.ID,
		"process": map[string]any{
			"terminal":        false, // a terminal cannot be checkpointed
			"user":            map[string]any{"uid": 0, "gid": 0},
			"args":            spec.Args,
			"env":             env,
			"cwd":             cwd,
			"noNewPrivileges": true,
		},
		// Not read-only: runsc puts a per-sandbox overlay on top (--overlay2),
		// so the shared rootfs directory on the host is never written to.
		"root": map[string]any{"path": spec.Rootfs, "readonly": false},
		"mounts": []map[string]any{
			{"destination": "/proc", "type": "proc", "source": "proc"},
			{"destination": "/dev", "type": "tmpfs", "source": "tmpfs"},
			{"destination": "/sys", "type": "sysfs", "source": "sysfs", "options": []string{"nosuid", "noexec", "nodev", "ro"}},
			{"destination": "/tmp", "type": "tmpfs", "source": "tmpfs"},
		},
		"linux": map[string]any{
			"cgroupsPath": "/agentbox/" + spec.ID,
			"resources":   resources,
			"namespaces": []map[string]any{
				{"type": "pid"}, {"type": "network"}, {"type": "ipc"}, {"type": "uts"}, {"type": "mount"},
			},
		},
	}
	return json.MarshalIndent(cfg, "", "  ")
}
