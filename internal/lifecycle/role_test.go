package lifecycle

import "testing"

func TestDetectRole(t *testing.T) {
	cases := []struct {
		name          string
		supervisedEnv string
		want          Role
	}{
		{"默认为监督进程", "", RoleSupervisor},
		{"环境变量标记为工作进程", "1", RoleWorker},
		{"环境变量非 1 不算工作进程", "true", RoleSupervisor},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := DetectRole(c.supervisedEnv); got != c.want {
				t.Errorf("DetectRole(%q) = %v, want %v", c.supervisedEnv, got, c.want)
			}
		})
	}
}

func TestRole_ProcessMode(t *testing.T) {
	if got := RoleWorker.ProcessMode(); got != "supervised" {
		t.Errorf("RoleWorker.ProcessMode() = %q, want supervised", got)
	}
	if got := RoleSupervisor.ProcessMode(); got != "supervisor" {
		t.Errorf("RoleSupervisor.ProcessMode() = %q, want supervisor", got)
	}
}
