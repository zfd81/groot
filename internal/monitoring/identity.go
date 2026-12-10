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

// ResolveHostIdentity normalizes the OS hostname for host grouping. When the
// hostname cannot be read or is blank, it returns an empty identity. The local
// sampler turns that into a bounded per-instance failure instead of inventing
// an address-derived host identity that could collide across workers.
func ResolveHostIdentity(_ string, hostname func() (string, error)) HostIdentity {
	name, err := hostname()
	if err != nil || strings.TrimSpace(name) == "" {
		return HostIdentity{}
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
		log.Error("读取操作系统主机名失败，监控将报告该实例不可用", zap.Error(err), zap.String("advertise_host", advertiseHost))
		return HostIdentity{}
	}
	if strings.TrimSpace(name) == "" {
		log.Error("操作系统主机名为空白，监控将报告该实例不可用", zap.String("advertise_host", advertiseHost))
		return HostIdentity{}
	}
	return ResolveHostIdentity(advertiseHost, func() (string, error) { return name, nil })
}
