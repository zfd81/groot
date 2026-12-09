# Python 插件停止超时可配置设计文档

## 一、功能设计

### 1.1 功能概述

为 Python 插件托管系统添加可配置的停止超时机制，允许用户在全局配置文件中设置插件进程的优雅停止等待时间，避免关闭耗时的插件被强制杀死导致 macOS 崩溃报告。

### 1.2 能力清单

- 支持在 `plugin.yaml` 中配置全局 `stop_timeout` 字段
- 配置对所有插件生效，无需逐个插件设置
- 未配置时使用默认值 30 秒
- 插件停止超时后仍会被强制杀死（保护机制）
- 无插件时配置不生效，不影响系统行为

### 1.3 设计细节

#### 配置结构

在 `~/.groot/plugins/plugin.yaml` 中添加 `stop_timeout` 字段：

```yaml
# Python 插件全局配置
startup_timeout: 180s    # 启动超时（已存在）
request_timeout: 120s    # 请求超时（已存在）
stop_timeout: 30s        # 停止超时（新增）
permission:
  asr-router: chat
```

#### 数据结构

`GlobalConfig` 结构体新增 `StopTimeout` 字段：

```go
type GlobalConfig struct {
    StartupTimeout time.Duration     `yaml:"startup_timeout"`
    RequestTimeout time.Duration     `yaml:"request_timeout"`
    StopTimeout    time.Duration     `yaml:"stop_timeout"`  // 新增
    Permission     map[string]string `yaml:"permission"`
}
```

#### 默认值

- `stop_timeout` 默认值：**30 秒**
- 配置值必须大于 0，否则返回错误并使用默认配置
- 与现有 `startup_timeout`（180s）、`request_timeout`（120s）保持一致的设计

#### 传递链路

1. `plugin.yaml` → `LoadGlobalConfig()` 读取配置
2. `Manager.Start()` 将 `m.cfg.StopTimeout` 传递给 `supervisorConfig.StopTimeout`
3. `newSupervisor()` 使用配置值初始化 `supervisor.stopTimeout`
4. `supervisor.shutdown()` 使用 `stopTimeout` 控制等待时间

#### 关闭流程

```
收到停止信号
  ↓
关闭 stdin（生命线）
  ↓
发送 SIGTERM
  ↓
等待 stop_timeout（默认 30s）
  ├─ 进程退出 → 完成
  └─ 超时 → 发送 SIGKILL → 再等待 stop_timeout → 完成
```

#### 无插件场景

- `Manager.Stop()` 检查 `m.sup == nil` 时直接返回
- 不启动 Python 进程，配置不生效
- 不影响主程序退出流程

## 二、迭代说明

### 2.1 与上一版差异

- **新增**：`GlobalConfig.StopTimeout` 字段及 YAML 配置支持
- **新增**：`DefaultGlobalConfig()` 中 `StopTimeout` 默认值 30 秒
- **新增**：`LoadGlobalConfig()` 中 `stop_timeout` 的校验逻辑
- **修改**：`Manager.Start()` 中创建 supervisor 时传递 `StopTimeout` 配置
- **调整**：插件停止超时从硬编码 10 秒改为可配置（默认 30 秒）

### 2.2 解决的问题

- **问题**：插件关闭超过 10 秒被 SIGKILL 强制杀死，触发 macOS "Python 意外退出" 崩溃报告
- **原因**：`StopTimeout` 硬编码为 10 秒，且未从配置传递到 supervisor
- **方案**：添加可配置的 `stop_timeout`，默认值提升到 30 秒，允许用户根据插件特性调整

### 2.3 影响范围

- **配置层**：`internal/plugin/config.go` - 新增字段和校验
- **业务层**：`internal/plugin/manager.go` - 传递配置到 supervisor
- **监督层**：无需修改（已支持 `StopTimeout` 参数）
- **文档**：`README.md` 插件配置章节需更新
- **测试**：`internal/plugin/config_test.go` 需新增 `stop_timeout` 测试用例

### 2.4 兼容性说明

- 开发阶段，不考虑向后兼容
- 老配置文件缺少 `stop_timeout` 字段时使用默认值
- 配置文件中 `stop_timeout` 为 0 或负数时返回错误并使用默认配置
