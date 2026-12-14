// internal/webfiles/import.go
package webfiles

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/zfd81/groot/internal/agent"
	"github.com/zfd81/groot/internal/agentdir"
	"github.com/zfd81/groot/internal/mcp"
	"github.com/zfd81/groot/internal/plugin"
	"gopkg.in/yaml.v3"
)

const (
	// MaxImportFiles 是一次导入允许的文件数上限。
	MaxImportFiles = 500
	// MaxImportTotalSize 是一次导入允许的文件总大小上限。
	MaxImportTotalSize = 64 << 20
)

// ErrPluginsNotInitialized 表示 plugins/ 目录不存在：需要先运行 groot plugins init。
var ErrPluginsNotInitialized = errors.New("plugins dir not initialized")

// ImportFile 是一个待导入文件：RelPath 是相对资源根的路径（使用 "/" 分隔），
// Size 由调用方在解析 multipart 时提供；Open 按需返回文件内容。
// Open 必须可重复调用，每次返回一个新的 reader：计划阶段读取运行时标识，
// 发布阶段会再次读取内容。
type ImportFile struct {
	RelPath string
	Size    int64
	Open    func() (io.ReadCloser, error)
}

// ImportError 是导入校验失败的可读错误，handler 依据 Status 与 Code 映射 HTTP 响应。
// Status 缺省 400，Code 缺省 invalid_request。
type ImportError struct {
	Status int
	Code   string
	Reason string
}

// Error 返回面向用户的具体原因。
func (e *ImportError) Error() string {
	if e == nil {
		return ""
	}
	if e.Reason != "" {
		return e.Reason
	}
	if e.Code != "" {
		return e.Code
	}
	return "import failed"
}

// importErrorf 构造带默认 code 的 ImportError。
func importErrorf(status int, format string, args ...any) *ImportError {
	code := "invalid_request"
	switch status {
	case 409:
		code = "exists"
	case 413:
		code = "file_too_large"
	}
	return &ImportError{Status: status, Code: code, Reason: fmt.Sprintf(format, args...)}
}

// importPlan 是一次导入的校验结果与落点计划。
// files 的 RelPath 已去掉资源根段；MCP 为单个文件，记录在 mcpFile。
type importPlan struct {
	kind      string
	name      string
	agent     string
	parentRel string
	targetRel string
	manifest  string
	files     []ImportFile
	mcpFile   *ImportFile
}

// planImport 校验一次导入请求并给出落点计划；它不创建目录、不写入文件。
// 为校验运行时标识唯一性，只会读取待导入的 Skill SKILL.md 与 MCP 配置内容；
// 其余内容校验（Agent 定义、完整 MCP 配置等）由发布阶段的暂存校验负责。
//
// kind 取 skill / mcp / agent / plugin。Skill / Agent / Plugin 的所有 RelPath
// 首段必须相同，该段即资源名；MCP 必须正好一个 .json 文件。
func (s *Service) planImport(kind, agentName string, files []ImportFile) (*importPlan, error) {
	switch kind {
	case "skill", "mcp", "agent", "plugin":
	default:
		return nil, importErrorf(400, "未知的资源类型 %q", kind)
	}
	if len(files) == 0 {
		return nil, importErrorf(400, "没有可导入的文件")
	}
	if len(files) > MaxImportFiles {
		return nil, importErrorf(400, "文件数 %d 超过上限 %d", len(files), MaxImportFiles)
	}

	// 逐段校验路径，同时拒绝重复路径与运行资产排除项。
	seen := make(map[string]struct{}, len(files))
	parsed := make([][]string, len(files))
	for i, f := range files {
		if f.RelPath == "" {
			return nil, importErrorf(400, "文件路径不能为空")
		}
		segs := strings.Split(f.RelPath, "/")
		for _, seg := range segs {
			if !validFileName(seg) {
				return nil, importErrorf(400, "文件路径 %q 含非法段 %q", f.RelPath, seg)
			}
		}
		if _, dup := seen[f.RelPath]; dup {
			return nil, importErrorf(400, "文件路径 %q 重复", f.RelPath)
		}
		seen[f.RelPath] = struct{}{}
		if importPathExcluded(kind, segs) {
			return nil, importErrorf(400, "文件路径 %q 属于导入排除项", f.RelPath)
		}
		parsed[i] = segs
	}

	// 同一批里一个 RelPath 不能同时是另一个的目录前缀（如 "p/a" 与 "p/a/b"）：
	// 写入阶段前者作为文件会挡住后者的父目录，触发 ENOTDIR/EISDIR 一类 500。
	// 在计划阶段预检并返回 400，保证不创建暂存目录、不产生半成品。
	for _, segs := range parsed {
		for i := 1; i < len(segs); i++ {
			prefix := strings.Join(segs[:i], "/")
			if _, ok := seen[prefix]; ok {
				return nil, importErrorf(400, "文件路径 %q 与 %q 冲突：同一路径不能同时是文件和目录", prefix, strings.Join(segs, "/"))
			}
		}
	}

	plan := &importPlan{kind: kind}
	if kind == "mcp" {
		if len(files) != 1 {
			return nil, importErrorf(400, "MCP 配置只能包含一个 .json 文件")
		}
		segs := parsed[0]
		if len(segs) != 1 || !strings.HasSuffix(segs[0], ".json") {
			return nil, importErrorf(400, "MCP 配置必须是单个 .json 文件")
		}
		plan.name = strings.TrimSuffix(segs[0], ".json")
		if plan.name == "" {
			return nil, importErrorf(400, "MCP 文件名不能为空")
		}
		plan.mcpFile = &files[0]
	} else {
		root := parsed[0][0]
		for _, segs := range parsed {
			if len(segs) < 2 {
				return nil, importErrorf(400, "文件必须位于资源目录内")
			}
			if segs[0] != root {
				return nil, importErrorf(400, "资源目录内文件的根段必须一致")
			}
		}
		plan.name = root
		plan.files = make([]ImportFile, len(files))
		for i := range files {
			plan.files[i] = files[i]
			plan.files[i].RelPath = strings.Join(parsed[i][1:], "/")
		}
	}

	if err := validateImportName(kind, plan.name); err != nil {
		return nil, err
	}
	if kind == "agent" || kind == "plugin" {
		if agentName != "" {
			return nil, importErrorf(400, "%s 导入不接受所属 Agent", kind)
		}
	}

	// 解析落点、校验父目录。
	var agentAbs, agentRel string
	switch kind {
	case "skill", "mcp":
		if agentName == "" || isMainAgentName(agentName) {
			agentName = agentdir.MainAgentName
		}
		if !scaffoldNameRe.MatchString(agentName) {
			return nil, importErrorf(400, "所属 Agent 名称 %q 非法", agentName)
		}
		plan.agent = agentName
		agentRel = path.Join(agentdir.AgentsDir, agentName)
		abs, _, err := s.res.Resolve(agentRel)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(abs)
		if err != nil || !info.IsDir() {
			return nil, ErrNotFound
		}
		agentAbs = abs
		if kind == "skill" {
			plan.parentRel = path.Join(agentRel, agentdir.SkillsDir)
			plan.targetRel = path.Join(plan.parentRel, plan.name)
			plan.manifest = "SKILL.md"
		} else {
			plan.parentRel = path.Join(agentRel, agentdir.MCPDir)
			plan.targetRel = path.Join(plan.parentRel, plan.name+".json")
		}
	case "agent":
		plan.parentRel = agentdir.AgentsDir
		plan.targetRel = path.Join(agentdir.AgentsDir, plan.name)
		plan.manifest = agentdir.DefinitionFile
		if err := s.requireDir(agentdir.AgentsDir); err != nil {
			return nil, err
		}
	case "plugin":
		plan.parentRel = "plugins"
		plan.targetRel = path.Join("plugins", plan.name)
		plan.manifest = "app/main.py"
		if err := s.requireDir("plugins"); err != nil {
			return nil, ErrPluginsNotInitialized
		}
		if plugin.PluginNameConflicts(plugin.PluginsDir(s.res.Home()), plan.name, "") {
			return nil, importErrorf(409, "插件名 %q 已存在", plan.name)
		}
	}

	// 必需文件（去根后的精确路径）。
	if err := requireImportFiles(kind, plan.files); err != nil {
		return nil, err
	}

	// 大小预算：单文件与合计都在计划阶段按调用方提供的大小判定。
	var total int64
	for _, f := range files {
		if f.Size > MaxUploadSize {
			return nil, importErrorf(413, "文件 %q 超过单文件上限 %d 字节", f.RelPath, int64(MaxUploadSize))
		}
		if total > MaxImportTotalSize-f.Size {
			return nil, importErrorf(413, "导入文件合计超过上限 %d 字节", int64(MaxImportTotalSize))
		}
		total += f.Size
	}

	// 解析目标位置并快速探测已存在（真正的原子占位由发布阶段完成）。
	targetAbs, _, err := s.res.Resolve(plan.targetRel)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(targetAbs); err == nil {
		return nil, ErrExists
	} else if !os.IsNotExist(err) {
		return nil, ErrNotFound
	}

	// 运行时标识来自资源内容本身（Skill frontmatter name / MCP 配置 name），
	// 与落盘使用的资源名无关。内容解析失败按 400 拒绝。
	runtimeName := plan.name
	switch kind {
	case "skill":
		var skillFile *ImportFile
		for i := range plan.files {
			if plan.files[i].RelPath == "SKILL.md" {
				skillFile = &plan.files[i]
				break
			}
		}
		if skillFile == nil {
			return nil, importErrorf(400, "skill 缺少必需文件 SKILL.md")
		}
		data, err := readImportFileContent(*skillFile)
		if err != nil {
			return nil, importErrorf(400, "读取 SKILL.md 失败: %v", err)
		}
		runtimeName, err = parseSkillFrontmatter(data)
		if err != nil {
			return nil, importErrorf(400, "%v", err)
		}
	case "mcp":
		data, err := readImportFileContent(*plan.mcpFile)
		if err != nil {
			return nil, importErrorf(400, "读取 MCP 配置失败: %v", err)
		}
		var cfg struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(data, &cfg); err != nil {
			return nil, importErrorf(400, "MCP 配置 JSON 解析失败: %v", err)
		}
		runtimeName = strings.TrimSpace(cfg.Name)
		if runtimeName == "" {
			return nil, importErrorf(400, "MCP 配置缺少 name")
		}
	}

	// 运行时标识在所属 Agent 内必须唯一；已有文件中解析失败的项跳过。
	switch kind {
	case "skill":
		if skillNameInUse(agentAbs, runtimeName) {
			return nil, importErrorf(409, "Skill 名称 %q 已被同一 Agent 下的已有 Skill 使用", runtimeName)
		}
	case "mcp":
		if mcpNameInUse(agentAbs, runtimeName) {
			return nil, importErrorf(409, "MCP 名称 %q 已被同一 Agent 下的已有 MCP 配置使用", runtimeName)
		}
	}

	return plan, nil
}

// readImportFileContent 打开并读取一个待导入文件的全部内容，读取后关闭。
// Open 由调用方提供，读取失败统一由 planImport 映射为 400。
func readImportFileContent(f ImportFile) ([]byte, error) {
	if f.Open == nil {
		return nil, errors.New("文件打开函数为空")
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// importPathExcluded 判断路径是否命中导入排除项：
// 任一段为 __pycache__、文件后缀为 .pyc，或 Plugin 资源根下的首段为 models。
func importPathExcluded(kind string, segs []string) bool {
	for i, seg := range segs {
		if seg == "__pycache__" || strings.HasSuffix(seg, ".pyc") {
			return true
		}
		if kind == "plugin" && i == 1 && seg == "models" {
			return true
		}
	}
	return false
}

// validateImportName 按资源类型校验资源名。
func validateImportName(kind, name string) error {
	switch kind {
	case "skill", "mcp":
		if !scaffoldNameRe.MatchString(name) {
			return importErrorf(400, "名称 %q 不符合规则 %s", name, scaffoldNameRe.String())
		}
	case "agent":
		if !validAgentName(name) {
			return importErrorf(400, "Agent 名称 %q 非法", name)
		}
	case "plugin":
		if !plugin.ValidPluginName(name) {
			return importErrorf(400, "插件名 %q 不符合规则（小写字母或数字开头，仅小写字母、数字、下划线与连字符，且不能是保留名 healthz）", name)
		}
	}
	return nil
}

// requireImportFiles 校验必需文件在去根后的文件集合中精确存在。
func requireImportFiles(kind string, files []ImportFile) error {
	var required []string
	switch kind {
	case "skill":
		required = []string{"SKILL.md"}
	case "agent":
		required = []string{agentdir.DefinitionFile}
	case "plugin":
		required = []string{"app/__init__.py", "app/main.py", "requirements.txt"}
	default:
		return nil
	}
	present := make(map[string]struct{}, len(files))
	for _, f := range files {
		present[f.RelPath] = struct{}{}
	}
	for _, rel := range required {
		if _, ok := present[rel]; !ok {
			return importErrorf(400, "%s 缺少必需文件 %s", kind, rel)
		}
	}
	return nil
}

// requireDir 解析并确认 rel 存在且是目录。
func (s *Service) requireDir(rel string) error {
	abs, _, err := s.res.Resolve(rel)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return ErrNotFound
	}
	return nil
}

// skillNameInUse 报告 agentDir 下已有 Skill 的 frontmatter name 是否等于 name。
// 读取或解析失败的已有文件不参与比较。
func skillNameInUse(agentDir, name string) bool {
	skillsDir := filepath.Join(agentDir, agentdir.SkillsDir)
	entries, err := os.ReadDir(skillsDir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(skillsDir, entry.Name(), "SKILL.md"))
		if err != nil {
			continue
		}
		found, err := parseSkillFrontmatter(data)
		if err != nil {
			continue
		}
		if found == name {
			return true
		}
	}
	return false
}

// mcpNameInUse 报告 agentDir 下已有 MCP 配置的 name 是否等于 name。
// 读取、解析失败或缺少 name 的已有文件不参与比较。
func mcpNameInUse(agentDir, name string) bool {
	mcpDir := filepath.Join(agentDir, agentdir.MCPDir)
	entries, err := os.ReadDir(mcpDir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(mcpDir, entry.Name()))
		if err != nil {
			continue
		}
		var cfg struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(data, &cfg); err != nil {
			continue
		}
		if cfg.Name != "" && cfg.Name == name {
			return true
		}
	}
	return false
}

// parseSkillFrontmatter 解析 SKILL.md 的 frontmatter name：
// 去掉首尾空白后必须以 --- 开头，存在以 --- 开头的闭合行，闭合前的 YAML
// 可解析且 name 非空。
func parseSkillFrontmatter(data []byte) (string, error) {
	s := strings.TrimSpace(string(data))
	if !strings.HasPrefix(s, "---") {
		return "", errors.New("SKILL.md 缺少 frontmatter")
	}
	rest := s[len("---"):]
	idx := strings.Index(rest, "\n---")
	if idx < 0 {
		return "", errors.New("SKILL.md frontmatter 未闭合")
	}
	var fm struct {
		Name string `yaml:"name"`
	}
	if err := yaml.Unmarshal([]byte(rest[:idx]), &fm); err != nil {
		return "", fmt.Errorf("解析 SKILL.md frontmatter 失败: %w", err)
	}
	name := strings.TrimSpace(fm.Name)
	if name == "" {
		return "", errors.New("SKILL.md frontmatter 缺少 name")
	}
	return name, nil
}

// staleImportStagingAge 是暂存目录被视为崩溃残留的年龄阈值。
const staleImportStagingAge = 24 * time.Hour

// Import 把一组文件发布为 kind 指定的资源，返回目标相对路径。
//
// 发布流程：规划并校验 → 清理过期暂存 → 在目标父目录下写出暂存副本 →
// 在暂存上做内容校验 → 原子占位目标 → 按清单最后的顺序迁入内容。
// 任一步失败都会删除已占位的目标与暂存目录，不留下半成品。
func (s *Service) Import(kind, agentName string, files []ImportFile) (string, error) {
	plan, err := s.planImport(kind, agentName, files)
	if err != nil {
		return "", err
	}

	parentAbs := filepath.Join(s.res.Home(), filepath.FromSlash(plan.parentRel))
	if err := os.MkdirAll(parentAbs, 0o755); err != nil {
		return "", err
	}
	cleanStaleStaging(parentAbs)

	stagingDir, err := os.MkdirTemp(parentAbs, ".groot-import-")
	if err != nil {
		return "", err
	}
	targetAbs := filepath.Join(s.res.Home(), filepath.FromSlash(plan.targetRel))

	claimed := false
	committed := false
	defer func() {
		if committed {
			return
		}
		if claimed {
			removeImportTarget(plan.kind, targetAbs)
		}
		_ = os.RemoveAll(stagingDir)
	}()

	if err := writeImportStaging(plan, stagingDir); err != nil {
		return "", err
	}

	if plan.kind == "mcp" {
		data, err := os.ReadFile(filepath.Join(stagingDir, filepath.FromSlash(plan.mcpFile.RelPath)))
		if err != nil {
			return "", err
		}
		if err := validateMCPImport(data); err != nil {
			return "", err
		}
		f, err := os.OpenFile(targetAbs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return "", claimImportError(err)
		}
		claimed = true
		if _, err := f.Write(data); err != nil {
			_ = f.Close()
			return "", err
		}
		if err := f.Close(); err != nil {
			return "", err
		}
		committed = true
		_ = os.RemoveAll(stagingDir)
		return plan.targetRel, nil
	}

	if err := validateStagedDirImport(plan, stagingDir); err != nil {
		return "", err
	}
	if err := os.Mkdir(targetAbs, 0o755); err != nil {
		return "", claimImportError(err)
	}
	claimed = true
	if err := publishStagedDir(plan, stagingDir, targetAbs); err != nil {
		return "", err
	}
	committed = true
	_ = os.RemoveAll(stagingDir)
	return plan.targetRel, nil
}

// writeImportStaging 把待导入内容写到暂存目录：
// 目录类写出完整的 <name>/ 子树，MCP 写出单个 <name>.json。
func writeImportStaging(plan *importPlan, stagingDir string) error {
	if plan.kind == "mcp" {
		if plan.mcpFile == nil {
			return importErrorf(400, "MCP 配置缺失")
		}
		data, err := readImportFileContent(*plan.mcpFile)
		if err != nil {
			return importErrorf(400, "读取 MCP 配置失败: %v", err)
		}
		return os.WriteFile(filepath.Join(stagingDir, filepath.FromSlash(plan.mcpFile.RelPath)), data, 0o644)
	}
	root := filepath.Join(stagingDir, plan.name)
	if err := os.MkdirAll(root, 0o755); err != nil {
		return err
	}
	for _, f := range plan.files {
		data, err := readImportFileContent(f)
		if err != nil {
			return importErrorf(400, "读取文件 %q 失败: %v", f.RelPath, err)
		}
		dest := filepath.Join(root, filepath.FromSlash(f.RelPath))
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(dest, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// validateStagedDirImport 在暂存副本上做目录类资源的内容校验。
// Plugin 只要求必需文件存在，已由 planImport 校验。
func validateStagedDirImport(plan *importPlan, stagingDir string) error {
	root := filepath.Join(stagingDir, plan.name)
	switch plan.kind {
	case "skill":
		data, err := os.ReadFile(filepath.Join(root, plan.manifest))
		if err != nil {
			return err
		}
		if _, err := parseSkillFrontmatter(data); err != nil {
			return importErrorf(400, "%v", err)
		}
	case "agent":
		data, err := os.ReadFile(filepath.Join(root, plan.manifest))
		if err != nil {
			return err
		}
		if err := agent.ValidateDefinition(data); err != nil {
			return importErrorf(400, "Agent 定义校验失败: %v", err)
		}
	}
	return nil
}

// validateMCPImport 校验 MCP 配置内容：JSON 可解析、name 非空、type 合法，
// 活动配置必须具备对应连接字段，并通过 mcp.MCPConfig.Validate()。
func validateMCPImport(data []byte) error {
	var cfg mcp.MCPConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return importErrorf(400, "MCP 配置 JSON 解析失败: %v", err)
	}
	if strings.TrimSpace(cfg.Name) == "" {
		return importErrorf(400, "MCP 配置缺少 name")
	}
	switch cfg.Type {
	case mcp.MCPTypeStdio, mcp.MCPTypeSSE, mcp.MCPTypeStreamableHTTP:
	default:
		return importErrorf(400, "MCP 配置 type %q 非法（必须是 stdio、sse 或 streamable_http）", cfg.Type)
	}
	if cfg.IsActive {
		if cfg.Type == mcp.MCPTypeStdio {
			if strings.TrimSpace(cfg.Command) == "" {
				return importErrorf(400, "活动的 stdio MCP 配置缺少 command")
			}
		} else if strings.TrimSpace(cfg.BaseURL) == "" {
			return importErrorf(400, "活动的 %s MCP 配置缺少 baseUrl", cfg.Type)
		}
	}
	if err := cfg.Validate(); err != nil {
		return importErrorf(400, "MCP 配置校验失败: %v", err)
	}
	return nil
}

// publishStagedDir 把暂存目录内的文件按发布顺序迁入已占位的目标目录。
// 清单文件最后迁入：Skill 为 SKILL.md，Agent 为 agent.md，Plugin 为 app/main.py。
func publishStagedDir(plan *importPlan, stagingDir, targetAbs string) error {
	root := filepath.Join(stagingDir, plan.name)
	for _, f := range orderedImportFiles(plan) {
		src := filepath.Join(root, filepath.FromSlash(f.RelPath))
		dst := filepath.Join(targetAbs, filepath.FromSlash(f.RelPath))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		if err := os.Rename(src, dst); err != nil {
			return err
		}
	}
	if plan.kind == "agent" {
		for _, sub := range []string{agentdir.MCPDir, agentdir.SkillsDir} {
			if err := os.MkdirAll(filepath.Join(targetAbs, sub), 0o755); err != nil {
				return err
			}
		}
	}
	return nil
}

// orderedImportFiles 返回按发布顺序排列的文件：
// Skill 的 SKILL.md、Agent 的 agent.md 最后；Plugin 先 app/__init__.py 与
// requirements.txt，其余随后，最后 app/main.py。
func orderedImportFiles(plan *importPlan) []ImportFile {
	switch plan.kind {
	case "skill":
		return moveImportFileLast(plan.files, "SKILL.md")
	case "agent":
		return moveImportFileLast(plan.files, agentdir.DefinitionFile)
	case "plugin":
		first := make([]ImportFile, 0, 2)
		middle := make([]ImportFile, 0, len(plan.files))
		last := make([]ImportFile, 0, 1)
		for _, f := range plan.files {
			switch f.RelPath {
			case "app/main.py":
				last = append(last, f)
			case "app/__init__.py", "requirements.txt":
				first = append(first, f)
			default:
				middle = append(middle, f)
			}
		}
		return append(append(first, middle...), last...)
	default:
		return plan.files
	}
}

// moveImportFileLast 保持其余文件的相对顺序，把 rel 对应的文件移到末尾。
func moveImportFileLast(files []ImportFile, rel string) []ImportFile {
	out := make([]ImportFile, 0, len(files))
	var last []ImportFile
	for _, f := range files {
		if f.RelPath == rel {
			last = append(last, f)
			continue
		}
		out = append(out, f)
	}
	return append(out, last...)
}

// claimImportError 把原子占位失败映射为既有错误：已存在 → ErrExists，
// 父目录消失 → ErrNotFound，其余保持原样。
func claimImportError(err error) error {
	switch {
	case os.IsExist(err):
		return ErrExists
	case os.IsNotExist(err):
		return ErrNotFound
	default:
		return err
	}
}

// removeImportTarget 删除已占位的目标：目录整体删除，MCP 单文件直接删除。
func removeImportTarget(kind, targetAbs string) {
	if kind == "mcp" {
		_ = os.Remove(targetAbs)
		return
	}
	_ = os.RemoveAll(targetAbs)
}

// cleanStaleStaging 删除父目录下 mtime 超过 24 小时的 .groot-import-* 条目。
// 目录不存在或不可读时静默跳过。
func cleanStaleStaging(parentAbs string) {
	entries, err := os.ReadDir(parentAbs)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-staleImportStagingAge)
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), ".groot-import-") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(parentAbs, entry.Name()))
		}
	}
}
