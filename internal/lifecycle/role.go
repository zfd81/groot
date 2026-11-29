package lifecycle

// EnvSupervised 是监督进程拉起工作进程时设置的环境变量；值为 "1" 表示工作进程。
const EnvSupervised = "GROOT_SUPERVISED"

// Role 是进程在双进程模型中的角色。
type Role int

const (
	// RoleSupervisor 监督进程：不加载业务，只拉起并看护工作进程。
	RoleSupervisor Role = iota
	// RoleWorker 工作进程：由监督进程拉起，承担全部业务，支持重启。
	RoleWorker
)

// DetectRole 判定角色：环境变量 GROOT_SUPERVISED=1 → Worker；否则 Supervisor。
func DetectRole(supervisedEnv string) Role {
	if supervisedEnv == "1" {
		return RoleWorker
	}
	return RoleSupervisor
}

// ProcessMode 返回健康检查与 status 命令展示用的模式字符串。
func (r Role) ProcessMode() string {
	switch r {
	case RoleWorker:
		return "supervised"
	default:
		return "supervisor"
	}
}
