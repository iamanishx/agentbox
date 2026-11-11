package sandbox

import (
	"encoding/json"
	"testing"
)

func TestOCIConfig(t *testing.T) {
	raw, err := OCIConfig(Spec{
		ID: "sb1", Rootfs: "/images/python", Args: []string{"python3", "agent.py"},
		Env: map[string]string{"B": "2", "A": "1"}, MemoryMB: 512, CPUMillis: 500, PidsLimit: 256,
	})
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Process struct {
			Terminal bool
			Env      []string
		}
		Root  struct{ Path string }
		Linux struct {
			CgroupsPath string
			Resources   struct {
				Memory struct{ Limit int64 }
				CPU    struct{ Quota, Period int64 }
				Pids   struct{ Limit int64 }
			}
		}
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Process.Terminal {
		t.Error("terminal must be off so the sandbox can be checkpointed")
	}
	if got := cfg.Process.Env[1:]; len(got) != 2 || got[0] != "A=1" || got[1] != "B=2" {
		t.Errorf("env = %v, want sorted A=1 B=2 after PATH", got)
	}
	res := cfg.Linux.Resources
	if res.Memory.Limit != 512<<20 || res.CPU.Quota != 50000 || res.CPU.Period != 100000 || res.Pids.Limit != 256 {
		t.Errorf("resources = %+v", res)
	}
	if cfg.Root.Path != "/images/python" || cfg.Linux.CgroupsPath != "/agentbox/sb1" {
		t.Errorf("root = %q, cgroupsPath = %q", cfg.Root.Path, cfg.Linux.CgroupsPath)
	}
}

func TestOCIConfigRejectsBadInput(t *testing.T) {
	for _, spec := range []Spec{
		{ID: "../x", Rootfs: "/r", Args: []string{"x"}},
		{ID: "ok", Args: []string{"x"}},
		{ID: "ok", Rootfs: "/r"},
	} {
		if _, err := OCIConfig(spec); err == nil {
			t.Errorf("OCIConfig(%+v) succeeded, want error", spec)
		}
	}
}

func TestApplyDefaults(t *testing.T) {
	spec := Spec{MemoryMB: 512}
	spec.ApplyDefaults()
	if spec.MemoryMB != 512 || spec.CPUMillis != 2000 || spec.PidsLimit != 1024 {
		t.Errorf("defaults = %+v, want the set value kept and the rest filled", spec)
	}
}
