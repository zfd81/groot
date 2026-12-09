package monitoring

import (
	"strings"

	"go.uber.org/zap"

	"github.com/zfd81/groot/internal/logger"
)

// HostIdentity identifies a host independently of its instance addresses.
type HostIdentity struct {
	HostID   string
	Hostname string
}

// ResolveHostIdentity normalizes the OS hostname for host grouping.
func ResolveHostIdentity(advertiseHost string, hostname func() (string, error)) HostIdentity {
	name, err := hostname()
	if err != nil || strings.TrimSpace(name) == "" {
		return HostIdentity{
			HostID:   "unknown-" + advertiseHost,
			Hostname: "未知主机",
		}
	}
	return HostIdentity{
		HostID:   strings.ToLower(strings.TrimSpace(name)),
		Hostname: name,
	}
}

// ResolveHostIdentityForStartup resolves identity and records the operating
// system hostname failure at the integration boundary. Collection itself does
// not retry hostname resolution or mutate identity.
func ResolveHostIdentityForStartup(advertiseHost string, hostname func() (string, error), log *logger.Logger) HostIdentity {
	name, err := hostname()
	if err != nil {
		log.Error("读取操作系统主机名失败，使用未知主机身份", zap.Error(err), zap.String("advertise_host", advertiseHost))
		return HostIdentity{HostID: "unknown-" + advertiseHost, Hostname: "未知主机"}
	}
	if strings.TrimSpace(name) == "" {
		log.Error("操作系统主机名为空白，使用未知主机身份", zap.String("advertise_host", advertiseHost))
	}
	return ResolveHostIdentity(advertiseHost, func() (string, error) { return name, nil })
}
