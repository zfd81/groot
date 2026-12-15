package logger

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/zfd81/groot/internal/config"
)

// Logger wraps zap.Logger with category support
type Logger struct {
	zap    *zap.Logger
	raw    *zap.Logger
	config config.LoggingConfig
}

// newSinks 根据配置一次性构建输出目标（stdout / 文件），
// 供宿主级别 logger 与插件旁路 logger 共享，避免重复创建文件写入器。
func newSinks(cfg config.LoggingConfig) []zapcore.WriteSyncer {
	sinks := []zapcore.WriteSyncer{}

	// stdout output
	if contains(cfg.Output, "stdout") {
		sinks = append(sinks, zapcore.AddSync(os.Stdout))
	}

	// file output
	if contains(cfg.Output, "file") && cfg.File.Directory != "" {
		sinks = append(sinks, zapcore.AddSync(getFileWriter(cfg.File)))
	}

	return sinks
}

// buildZap 使用共享的输出目标与给定最低级别构建 zap logger
func buildZap(encoder zapcore.Encoder, sinks []zapcore.WriteSyncer, min zapcore.Level) *zap.Logger {
	cores := make([]zapcore.Core, 0, len(sinks))
	for _, sink := range sinks {
		cores = append(cores, zapcore.NewCore(encoder, sink, min))
	}
	combined := zapcore.NewTee(cores...)

	// AddCallerSkip(1) 跳过 Info/Debug/Warn/Error 等包装方法，
	// 使 caller 字段指向真正的调用方而非本包内部
	return zap.New(combined, zap.AddCaller(), zap.AddCallerSkip(1))
}

// New creates a new logger instance
func New(cfg config.LoggingConfig) *Logger {
	encoder := getEncoder(cfg)
	sinks := newSinks(cfg)
	return &Logger{
		zap:    buildZap(encoder, sinks, getLevel(cfg.Level)),
		raw:    buildZap(encoder, sinks, zapcore.DebugLevel),
		config: cfg,
	}
}

// getEncoder returns JSON encoder
// 注意这里的键名与 reader.go standardLogKeys 保持一致
func getEncoder(cfg config.LoggingConfig) zapcore.Encoder {
	encoderConfig := zapcore.EncoderConfig{
		TimeKey:        "timestamp",
		LevelKey:       "level",
		NameKey:        "logger",
		CallerKey:      "caller",
		MessageKey:     "message",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.LowercaseLevelEncoder,
		EncodeTime:     zapcore.ISO8601TimeEncoder,
		EncodeDuration: zapcore.SecondsDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	}

	if cfg.Format == "json" {
		return zapcore.NewJSONEncoder(encoderConfig)
	}
	return zapcore.NewConsoleEncoder(encoderConfig)
}

// getLevel converts string to zap level
func getLevel(level string) zapcore.Level {
	switch strings.ToLower(level) {
	case "debug":
		return zapcore.DebugLevel
	case "info":
		return zapcore.InfoLevel
	case "warn":
		return zapcore.WarnLevel
	case "error":
		return zapcore.ErrorLevel
	default:
		return zapcore.InfoLevel
	}
}

// getFileWriter creates rotating file writer
func getFileWriter(cfg config.LogFileConfig) *rotatingWriter {
	return &rotatingWriter{
		directory:       cfg.Directory,
		filenamePattern: cfg.FilenamePattern,
		maxAge:          cfg.MaxAge, // reserved for future log cleanup
		currentDate:     "",         // force first write to create file
	}
}

// contains checks if string is in slice
func contains(slice []string, item string) bool {
	for _, s := range slice {
		if s == item {
			return true
		}
	}
	return false
}

// rotatingWriter handles file rotation by date
type rotatingWriter struct {
	directory       string
	filenamePattern string
	maxAge          int // reserved for future log cleanup
	currentDate     string
	currentFile     *os.File
	mu              sync.Mutex
}

// Write writes to current log file
func (w *rotatingWriter) Write(p []byte) (n int, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	today := time.Now().Format("2006-01-02")
	if today != w.currentDate {
		if w.currentFile != nil {
			w.currentFile.Close()
		}
		w.currentDate = today
		filename := strings.Replace(w.filenamePattern, "{date}", today, 1)
		// ensure directory exists
		if err := os.MkdirAll(w.directory, 0755); err != nil {
			return 0, err
		}
		path := filepath.Join(w.directory, filename)
		w.currentFile, err = os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
		if err != nil {
			return 0, err
		}
	}

	return w.currentFile.Write(p)
}

// LogEvent logs a structured event
func (l *Logger) LogEvent(event string, data interface{}) {
	l.zap.Info(event,
		zap.String("event", event),
		zap.Any("data", data),
	)
}

// LogRequest logs API request
func (l *Logger) LogRequest(method, path, taskID, caller string) {
	l.zap.Info("api_request",
		zap.String("event", "api_request"),
		zap.String("method", method),
		zap.String("path", path),
		zap.String("task_id", taskID),
		zap.String("caller", caller),
	)
}

// LogMCPHotReload logs MCP hot-reload event
func (l *Logger) LogMCPHotReload(action, mcpName, mcpType string, count int) {
	l.zap.Info("mcp_hot_reload",
		zap.String("event", "mcp_hot_reload"),
		zap.String("action", action),
		zap.String("mcp_name", mcpName),
		zap.String("mcp_type", mcpType),
		zap.Int("mcp_count", count),
	)
}

// Info logs info message
func (l *Logger) Info(msg string, fields ...zap.Field) {
	l.zap.Info(msg, fields...)
}

// Debug logs debug message
func (l *Logger) Debug(msg string, fields ...zap.Field) {
	l.zap.Debug(msg, fields...)
}

// Warn logs warning message
func (l *Logger) Warn(msg string, fields ...zap.Field) {
	l.zap.Warn(msg, fields...)
}

// Error logs error message
func (l *Logger) Error(msg string, fields ...zap.Field) {
	l.zap.Error(msg, fields...)
}

// LogPlugin 转发插件日志：只用于插件日志转发，不受宿主日志级别（logging.level）限制。
func (l *Logger) LogPlugin(level zapcore.Level, msg string, fields ...zap.Field) {
	if l.raw == nil {
		return
	}
	l.raw.Log(level, msg, fields...)
}

// NewNop creates a no-op logger for testing
// 无需配置 caller 选项：nop core 丢弃所有日志，caller 信息不会被编码输出
func NewNop() *Logger {
	return &Logger{zap: zap.NewNop(), raw: zap.NewNop()}
}

// Sync flushes any buffered log entries
func (l *Logger) Sync() error {
	return l.zap.Sync()
}

// With 派生携带固定字段的子 logger（如 session_id）
func (l *Logger) With(fields ...zap.Field) *Logger {
	raw := l.raw
	if raw == nil {
		raw = zap.NewNop()
	}
	return &Logger{
		zap:    l.zap.With(fields...),
		raw:    raw.With(fields...),
		config: l.config,
	}
}

// NewObserved 返回一个把日志记录到内存的 logger 及其观测器，供测试断言日志内容。
func NewObserved() (*Logger, *observer.ObservedLogs) {
	core, logs := observer.New(zapcore.DebugLevel)
	z := zap.New(core)
	return &Logger{zap: z, raw: z}, logs
}
