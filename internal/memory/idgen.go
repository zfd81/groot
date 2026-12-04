package memory

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"sync"
	"time"
)

// GenerateSessionID 生成会话ID
// 格式: {YYYYMMDDHHMMSSmmm}_{random4}
func GenerateSessionID() string {
	now := time.Now()
	ts := now.Format("20060102150405") + fmt.Sprintf("%03d", now.Nanosecond()/1000000)
	random := randomString(4)
	return fmt.Sprintf("%s_%s", ts, random)
}

// GenerateChatID 生成对话ID，所有来源（接口顶层对话、委派执行、定时任务）共用。
// 格式: {YYYYMMDDHHMMSSmmm}_{base36x4}，共 22 个字符；时间为本地时区、精确到毫秒。
// 同一进程内严格不重复，机制见 chatIDGenerator.next；夏令时回拨使本地时间重复的那一小时除外，见设计文档 1.4.2。
func GenerateChatID() string {
	chatIDs.mu.Lock()
	defer chatIDs.mu.Unlock()
	// 在锁内读取时间：锁外读取时，调度延迟会让较早的毫秒在锁内后到达。
	return chatIDs.next(time.Now())
}

// GenerateStepID 生成步骤ID
// 格式: {YYYYMMDD}-{HHMMSSmmm}-{random6}
func GenerateStepID() string {
	now := time.Now()
	date := now.Format("20060102")
	timeStr := now.Format("150405") + fmt.Sprintf("%03d", now.Nanosecond()/1000000)
	random := randomString(6)
	return fmt.Sprintf("%s-%s-%s", date, timeStr, random)
}

// randomString 生成指定长度的随机字符串（小写字母+数字）
func randomString(n int) string {
	const letters = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, n)
	randBytes := make([]byte, n)
	_, _ = rand.Read(randBytes)
	for i := range b {
		b[i] = letters[int(randBytes[i])%len(letters)]
	}
	return string(b)
}

// chatIDSuffixRange 是 chat_id 后缀的取值个数（36^4）。
const chatIDSuffixRange = 36 * 36 * 36 * 36

// MaxChildAgentNameLen 是 Agent 名允许的最大字符数（Unicode 码点）。
const MaxChildAgentNameLen = 31

// chatIDGenerator 保存生成 chat_id 所需的进程级状态。
type chatIDGenerator struct {
	mu      sync.Mutex
	lastMs  int64  // 最近一次生成所用的毫秒（Unix 毫秒）
	counter uint32 // lastMs 这一毫秒内已生成的个数
	offset  uint32 // lastMs 这一毫秒的随机起点，取值 0 到 36^4-1
}

var chatIDs chatIDGenerator

// next 不加锁，调用方须持有 g.mu。now 由调用方在锁内读取。
//
// 后缀取 (offset + counter) mod 36^4：进入新的毫秒时计数清零并重抽随机起点，
// 同一毫秒内依次递增，生成 36^4 个之后才回绕。时钟回退时沿用 lastMs 生成时间部分，
// 计数继续累加，不重抽起点，因此不会与该毫秒已生成的 ID 重复。
func (g *chatIDGenerator) next(now time.Time) string {
	ms := now.UnixMilli()
	if ms > g.lastMs {
		g.lastMs = ms
		g.counter = 0
		var seed [4]byte
		_, _ = rand.Read(seed[:])
		g.offset = binary.BigEndian.Uint32(seed[:]) % chatIDSuffixRange
	}
	suffix := (g.offset + g.counter) % chatIDSuffixRange
	g.counter++

	t := time.UnixMilli(g.lastMs)
	return fmt.Sprintf("%s%03d_%s", t.Format("20060102150405"), t.Nanosecond()/int(time.Millisecond), base36Encode4(suffix))
}

// base36Encode4 把 0..36^4-1 编码为定长 4 位 base36 字符串（小写字母+数字）。
func base36Encode4(v uint32) string {
	const letters = "0123456789abcdefghijklmnopqrstuvwxyz"
	b := make([]byte, 4)
	for i := 3; i >= 0; i-- {
		b[i] = letters[v%36]
		v /= 36
	}
	return string(b)
}
