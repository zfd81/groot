package webfiles

import (
	"bytes"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/zfd81/groot/internal/agentdir"
	"github.com/zfd81/groot/internal/memory"
	"github.com/zfd81/groot/internal/plugin"
)

// Entry 目录列表条目。
type Entry struct {
	Name     string `json:"name"`
	Type     string `json:"type"` // "dir" | "file"
	Size     int64  `json:"size"`
	Mtime    int64  `json:"mtime"` // 毫秒时间戳
	Readonly bool   `json:"readonly"`
}

// FileContent 文本读取结果。二进制文件 Binary=true 且 Content 为空。
type FileContent struct {
	Path     string `json:"path"`
	Readonly bool   `json:"readonly"`
	Binary   bool   `json:"binary"`
	Content  string `json:"content"`
}

// Service 文件面板的文件操作层，所有路径都经 Resolver 安全解析。
type Service struct {
	res *Resolver
}

// NewService 构造 Service；homeDir 必须存在。
func NewService(homeDir string) (*Service, error) {
	res, err := NewResolver(homeDir)
	if err != nil {
		return nil, err
	}
	return &Service{res: res}, nil
}

// Home 返回 home 目录绝对路径（供前端路径栏展示）。
func (s *Service) Home() string { return s.res.Home() }

// joinRel 拼接归一化相对路径。
func joinRel(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

// List 返回目录单层内容：过滤隐藏项与 .DS_Store，目录在前、按名排序。
// 目标不存在返回 ErrNotFound，非目录返回 ErrInvalid。
func (s *Service) List(rel string) ([]Entry, error) {
	abs, n, err := s.res.Resolve(rel)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, ErrNotFound
	}
	if !info.IsDir() {
		return nil, ErrInvalid
	}
	des, err := os.ReadDir(abs)
	if err != nil {
		return nil, ErrNotFound // fail-closed，不向外泄露细节
	}
	entries := make([]Entry, 0, len(des))
	for _, de := range des {
		child := joinRel(n, de.Name())
		if s.res.Hidden(child) || de.Name() == ".DS_Store" {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue // 读取途中被删的条目直接跳过
		}
		typ := "file"
		if de.IsDir() {
			typ = "dir"
		}
		entries = append(entries, Entry{
			Name:     de.Name(),
			Type:     typ,
			Size:     info.Size(),
			Mtime:    info.ModTime().UnixMilli(),
			Readonly: s.res.ReadOnly(child),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Type != entries[j].Type {
			return entries[i].Type == "dir"
		}
		return entries[i].Name < entries[j].Name
	})
	return entries, nil
}

// Read 读取文本文件内容；目录返回 ErrInvalid，超限 ErrTooLarge，
// 二进制文件返回 Binary=true 且不含内容。
func (s *Service) Read(rel string) (*FileContent, error) {
	abs, n, err := s.res.Resolve(rel)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, ErrNotFound
	}
	if info.IsDir() {
		return nil, ErrInvalid
	}
	if info.Size() > MaxTextSize {
		return nil, ErrTooLarge
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return nil, err
	}
	fc := &FileContent{Path: n, Readonly: s.res.ReadOnly(n) || s.res.ReadOnly(s.res.RealRel(abs, n))}
	if isBinary(data) {
		fc.Binary = true
		return fc, nil
	}
	fc.Content = string(data)
	return fc, nil
}

// isBinary 以前 8KB 是否含 NUL 字节判定二进制。
func isBinary(data []byte) bool {
	probe := data
	if len(probe) > 8192 {
		probe = probe[:8192]
	}
	return bytes.IndexByte(probe, 0) >= 0
}

// DownloadPath 解析下载目标，返回绝对路径与文件名；目录不可下载。
func (s *Service) DownloadPath(rel string) (abs string, name string, err error) {
	abs, n, err := s.res.Resolve(rel)
	if err != nil {
		return "", "", err
	}
	info, err := os.Stat(abs)
	if err != nil || info.IsDir() {
		return "", "", ErrNotFound
	}
	return abs, path.Base(n), nil
}

// validFileName 校验单段文件/目录名，用于上传路径段、占位建目录与改名目标。
// 规则针对"文件系统里合法的名字"，比创建 skill/mcp/agent 的标识符规则
// （scaffoldNameRe，ASCII 字母开头且 ≤64 字符）宽松：
//   - 非空，且不是 "." / ".."；
//   - 不以 "." 开头（隐藏项，与列表过滤一致）；
//   - 不以 "." 或空格结尾（Windows 会把尾点/尾空格折叠掉）；
//   - 不含 NUL/控制字符、路径分隔符（/ \）与 Windows 保留字符（: * ? " < > |）；
//   - 不超过 255 字节（文件系统单段上限）。
//
// 下划线、数字开头、Unicode、空格、加号等其余字符一律允许——
// 它们都是常见且合法的代码文件名（如 __init__.py、__pycache__）。
func validFileName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") {
		return false
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") {
		return false
	}
	if len(name) > 255 {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return false
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return false
		}
	}
	return true
}

// Write 保存已存在的文本文件；只读文件拒绝，超限拒绝。
func (s *Service) Write(rel, content string) error {
	if len(content) > MaxTextSize {
		return ErrTooLarge
	}
	abs, n, err := s.res.Resolve(rel)
	if err != nil {
		return err
	}
	if s.res.ReadOnly(n) || s.res.ReadOnly(s.res.RealRel(abs, n)) {
		return ErrReadOnly
	}
	info, err := os.Stat(abs)
	if err != nil {
		return ErrNotFound // 只允许保存已存在的文件（新建走 Scaffold 或上传）
	}
	if info.IsDir() {
		return ErrInvalid
	}
	return os.WriteFile(abs, []byte(content), 0o644)
}

// Rename 同目录改名；只读文件（或改名为只读文件名）拒绝。
// 受保护的条目（见 isProtectedPath、isAgentDefinitionFile、isTopLevelDir）禁止改名；
// Agent 目录（agents/<name>，非默认 Agent）可以改名，新名字须是合法的 Agent 名；
// 插件目录（plugins/<name>）可以改名，新名字须符合插件名规则且不与其它插件重名。
//
// 下列规则对两个路径各判一次：请求路径，以及条目的真实位置（见 entryRealRel；
// 改名目标的真实位置是真实父目录加新名字）。任一个命中即拒绝，
// 所以经符号链接别名访问同样被拒绝：
//   - 只读（Resolver.ReadOnly）：源与目标；
//   - 受保护条目（isProtectedPath）与 Agent 定义文件（isAgentDefinitionFile）：源；
//   - 一级目录（isTopLevelDir）：源；
//   - Agent 条目的新名字校验（isAgentEntry）：源；
//   - 插件条目的新名字校验（isPluginEntry）：真实目录的源。
//
// "仅支持同目录改名"与新名字的合法性（validFileName）只按请求路径判定。
func (s *Service) Rename(fromRel, toRel string) error {
	fromAbs, fromN, err := s.res.Resolve(fromRel)
	if err != nil {
		return err
	}
	if fromN == "" {
		return ErrInvalid // home 根不可改名
	}
	fromReal := s.entryRealRel(fromAbs, fromN)
	if s.res.ReadOnly(fromN) || s.res.ReadOnly(fromReal) {
		return ErrReadOnly
	}
	// 运行时按固定名称查找的条目禁止改名（与 Delete 规则一致）。
	// 按名称判定，先于存在性检查：受保护的名字无论是否存在都不接受改名。
	for _, p := range []string{fromN, fromReal} {
		if isProtectedPath(p) || isAgentDefinitionFile(p) {
			return ErrForbidden
		}
	}
	info, err := os.Lstat(fromAbs)
	if err != nil {
		return ErrNotFound
	}
	// 一级目录禁止改名：请求路径或真实位置是一级条目都算。
	if info.IsDir() && (isTopLevelDir(fromN) || isTopLevelDir(fromReal)) {
		return ErrForbidden
	}
	toAbs, toN, err := s.res.Resolve(toRel)
	if err != nil {
		return err
	}
	if s.res.ReadOnly(toN) || s.res.ReadOnly(s.entryRealRel(toAbs, toN)) {
		return ErrReadOnly
	}
	if path.Dir(fromN) != path.Dir(toN) {
		return ErrInvalid // 仅支持同目录改名
	}
	if !validFileName(path.Base(toN)) {
		return ErrInvalid
	}
	if isAgentEntry(fromN) || isAgentEntry(fromReal) {
		newName := path.Base(toN)
		// 默认 Agent 的名字不可被占用，无论改名的是目录还是文件。
		if isMainAgentName(newName) {
			return ErrInvalid
		}
		// 目录（含指向目录的符号链接）即 Agent，新名字须是合法的 Agent 名。
		if st, err := os.Stat(fromAbs); err == nil && st.IsDir() && !validAgentName(newName) {
			return ErrInvalid
		}
	}
	// 插件目录（plugins/<name>）改名时按插件名规则校验，并与其它插件查重。
	// 只对真实目录生效：plugins 根下的普通文件改名不受此约束。
	if isPluginEntry(fromN) || isPluginEntry(fromReal) {
		if st, err := os.Stat(fromAbs); err == nil && st.IsDir() {
			newName := path.Base(toN)
			if !plugin.ValidPluginName(newName) {
				return ErrInvalid
			}
			// except 用源插件名，允许 foo-bar → foo_bar 这类仅 -/_ 互换的改名。
			oldName := path.Base(fromN)
			if plugin.PluginNameConflicts(plugin.PluginsDir(s.res.Home()), newName, oldName) {
				return ErrExists
			}
		}
	}
	if _, err := os.Lstat(toAbs); err == nil {
		return ErrExists
	}
	return os.Rename(fromAbs, toAbs)
}

// isMainAgentName 判断 name 是否是默认 Agent 的名字。
// 大小写不敏感：macOS / Windows 的文件系统大小写不敏感，"Groot" 与 "groot" 是同一个目录。
func isMainAgentName(name string) bool {
	return strings.EqualFold(name, agentdir.MainAgentName)
}

// validAgentName 判断 name 能否作为新建或改名后的 Agent 名：
// 符合 scaffoldNameRe，不是默认 Agent 的名字，且不超过 memory.MaxAgentNameLen 个字符。
func validAgentName(name string) bool {
	return scaffoldNameRe.MatchString(name) &&
		!isMainAgentName(name) &&
		utf8.RuneCountInString(name) <= memory.MaxAgentNameLen
}

// isAgentPath 判断归一化相对路径 n 是否恰好是 agents/<name>（两段）。
// 首段按字面精确匹配：它是递归删除的准入条件之一（见 canDeleteRecursively），不做任何放宽。
func isAgentPath(n string) bool {
	segs := strings.Split(n, "/")
	return len(segs) == 2 && segs[0] == agentdir.AgentsDir && segs[1] != ""
}

// isAgentEntry 与 isAgentPath 判定同一件事，但首段大小写不敏感。
// 它只用于收紧规则（改名时校验新的 Agent 名），不用于放行递归删除。
func isAgentEntry(n string) bool {
	segs := strings.Split(n, "/")
	return len(segs) == 2 && strings.EqualFold(segs[0], agentdir.AgentsDir) && segs[1] != ""
}

// isPluginPath 判断归一化相对路径 n 是否恰好是 plugins/<name>（两段）。
// 首段按字面精确匹配：它是递归删除的准入条件之一（见 canDeleteRecursively），不做任何放宽。
func isPluginPath(n string) bool {
	segs := strings.Split(n, "/")
	return len(segs) == 2 && segs[0] == "plugins" && segs[1] != ""
}

// isPluginEntry 与 isPluginPath 判定同一件事，但首段大小写不敏感。
// 它只用于收紧规则（改名时校验新的插件名），不用于放行递归删除。
func isPluginEntry(n string) bool {
	segs := strings.Split(n, "/")
	return len(segs) == 2 && strings.EqualFold(segs[0], "plugins") && segs[1] != ""
}

// skillManifestFile 是技能目录的标记文件名：直接含有此常规文件的
// agents/<agent>/skills/<skill> 目录可整体递归删除。
const skillManifestFile = "SKILL.md"

// isSkillPath 判断归一化相对路径 n 是否恰好是 agents/<agent>/skills/<skill>（四段）。
// 首段与第三段按字面精确匹配：它是递归删除的准入条件之一（见 canDeleteRecursively），
// 不做任何放宽。
func isSkillPath(n string) bool {
	segs := strings.Split(n, "/")
	return len(segs) == 4 &&
		segs[0] == agentdir.AgentsDir &&
		segs[1] != "" &&
		segs[2] == agentdir.SkillsDir &&
		segs[3] != ""
}

// hasSkillManifest 判断 abs 目录下是否直接存在名为 SKILL.md 的常规文件；
// 同名目录、指向文件的符号链接、FIFO 等非常规条目都不算。Lstat 不跟随符号链接，
// 因此链接本身必须满足常规文件模式。
func hasSkillManifest(abs string) bool {
	info, err := os.Lstat(filepath.Join(abs, skillManifestFile))
	return err == nil && info.Mode().IsRegular()
}

// entryRealRel 返回条目自身的真实相对路径：父目录解析符号链接，末段保持原样。
// 末段不解析，因为被操作的是条目本身——agents/link 指向别处时，删除或改名的是
// 链接而不是它的目标。父目录不存在或解析失败时返回请求路径 n。
func (s *Service) entryRealRel(abs, n string) string {
	parent := ""
	if i := strings.LastIndex(n, "/"); i >= 0 {
		parent = n[:i]
	}
	return joinRel(s.res.RealRel(filepath.Dir(abs), parent), path.Base(n))
}

// isProtectedPath 判断归一化相对路径 n 是否是既不能删除也不能改名的条目：
//   - agents（全部 Agent 的根；它是符号链接时同样受保护，其余一级目录见 isTopLevelDir）
//   - agents/groot（默认 Agent 的目录）
//   - agents/groot/agent.md（默认 Agent 的定义文件，内容仍可编辑）
//   - agents/<name>/mcp、agents/<name>/skills（任一 Agent 的资源目录）
//
// 这些条目由注册表与加载器按固定名称查找，改名或删除会让 Agent 或其资源静默失效。
// 各段的比较都大小写不敏感：这是保护规则，在大小写不敏感的文件系统上
// 不同写法指向同一个条目，放宽匹配只会多拦、不会漏拦。
// 只按名称判定，不看条目类型，也不要求条目存在。
func isProtectedPath(n string) bool {
	segs := strings.Split(n, "/")
	if !strings.EqualFold(segs[0], agentdir.AgentsDir) {
		return false
	}
	switch len(segs) {
	case 1:
		return true
	case 2:
		return isMainAgentName(segs[1])
	case 3:
		if strings.EqualFold(segs[2], agentdir.MCPDir) || strings.EqualFold(segs[2], agentdir.SkillsDir) {
			return true
		}
		return isMainAgentName(segs[1]) && strings.EqualFold(segs[2], agentdir.DefinitionFile)
	default:
		return false
	}
}

// isAgentDefinitionFile 判断 n 是否是某个 Agent 的定义文件 agents/<name>/agent.md。
// 任一 Agent 的定义文件都不可删除、不可改名。大小写不敏感，理由同 isProtectedPath。
func isAgentDefinitionFile(n string) bool {
	segs := strings.Split(n, "/")
	return len(segs) == 3 &&
		strings.EqualFold(segs[0], agentdir.AgentsDir) &&
		strings.EqualFold(segs[2], agentdir.DefinitionFile)
}

// isTopLevelDir 判断 n 是否是 home 下的一级条目（agents、logs、plugins 等）。
// 一级目录既不能删除也不能改名；调用方需自行确认路径确实是目录，
// 并对请求路径与条目的真实位置各判一次。
func isTopLevelDir(n string) bool {
	return !strings.Contains(n, "/")
}

// Delete 删除文件、空目录、一个完整的 Agent 目录、一个完整的插件目录或一个完整
// 的技能目录；home 根、只读、隐藏、受保护的条目（见 isProtectedPath、
// isAgentDefinitionFile、isTopLevelDir）、其余非空目录均拒绝。
//
// 下列规则对两个路径各判一次：请求路径，以及条目的真实位置（见 entryRealRel）。
// 任一个命中即拒绝，所以经符号链接别名访问同样被拒绝：
//   - 只读（Resolver.ReadOnly）；
//   - 受保护条目（isProtectedPath）；
//   - Agent 定义文件（isAgentDefinitionFile）；
//   - 一级目录（isTopLevelDir）。
//
// 递归删除按条目类型分别满足对应条件；不满足时退回"仅空目录可删"：
//   - 所有类型共同的必要条件：条目本身是真实目录，不是符号链接（符号链接只移除
//     链接本身，不进入目标）；条目的真实位置与请求路径相同，即它确实是真实 home
//     下对应一级目录的直接子目录（该一级目录或其祖先是符号链接、别名时不成立）；
//   - plugins/<name>：请求路径恰好两段，首段字面等于 plugins；
//   - agents/<name>：请求路径恰好两段，首段字面等于 agents，且 <name> 不是默认
//     Agent 的名字（大小写不敏感）；
//   - agents/<agent>/skills/<skill>：请求路径恰好四段，首段、第三段分别字面等于
//     agents / skills，且技能目录下直接存在名为 SKILL.md 的常规文件（同名目录、
//     符号链接等非常规条目不算）。
//
// Agent 目录连同其 agent.md、mcp/、skills/ 一并删除；插件目录连同代码与依赖一并
// 删除；技能目录连同其说明文件、脚本与其他内容一并删除。
func (s *Service) Delete(rel string) error {
	abs, n, err := s.res.Resolve(rel)
	if err != nil {
		return err
	}
	if n == "" {
		return ErrInvalid
	}
	real := s.entryRealRel(abs, n)
	if s.res.ReadOnly(n) || s.res.ReadOnly(real) {
		return ErrReadOnly
	}
	// 按名称判定，先于存在性检查：受保护的名字无论是否存在都不接受删除。
	if isProtectedPath(n) || isProtectedPath(real) {
		return ErrForbidden
	}
	// 任一 Agent 的定义文件都不可删除（不只是默认 Agent）：删掉它会让该 Agent
	// 失去身份与系统提示，无法正常加载。
	if isAgentDefinitionFile(n) || isAgentDefinitionFile(real) {
		return ErrForbidden
	}
	info, err := os.Lstat(abs)
	if err != nil {
		return ErrNotFound
	}
	// 符号链接（无论指向文件还是目录）只移除链接本身。Lstat 不跟随链接，
	// 这个分支必须排在所有目录处理之前，保证链接永远到不了 os.RemoveAll。
	if info.Mode()&os.ModeSymlink != 0 {
		return os.Remove(abs)
	}
	if info.IsDir() {
		// 一级目录即使为空也不允许通过 Web 面板删除：请求路径或真实位置是一级条目都算。
		if isTopLevelDir(n) || isTopLevelDir(real) {
			return ErrForbidden
		}
		if canDeleteRecursively(n, real, abs) {
			return os.RemoveAll(abs)
		}
		des, err := os.ReadDir(abs)
		if err != nil {
			return ErrNotFound
		}
		if len(des) > 0 {
			return ErrNotEmpty
		}
		if err := os.Remove(abs); err != nil {
			return ErrNotEmpty // 检查与删除之间新增了内容等情况，fail-safe 映射
		}
		return nil
	}
	return os.Remove(abs)
}

// canDeleteRecursively 判断一个真实目录能否整体递归删除。n 是请求路径，
// real 是条目的真实位置（entryRealRel），abs 是条目的绝对路径。要求真实位置
// 与请求路径相同，并且：
//   - 请求路径恰好是 plugins/<name>；或
//   - 请求路径恰好是 agents/<name>，且 <name> 不是默认 Agent；或
//   - 请求路径恰好是 agents/<agent>/skills/<skill>，且 abs 下直接存在
//     SKILL.md 常规文件。
//
// 调用方须已确认条目是真实目录而非符号链接。
func canDeleteRecursively(n, real, abs string) bool {
	if real != n {
		return false
	}
	if isPluginPath(n) {
		return true
	}
	if isAgentPath(n) && !isMainAgentName(path.Base(n)) {
		return true
	}
	return isSkillPath(n) && hasSkillManifest(abs)
}

// Mkdir 在 dirRel 下创建单层目录 name。它是目录上传流程的占位原语：
// 先建出目标根目录以探测冲突，再逐个上传文件。已存在时返回 ErrExists。
//
// 不要用它实现通用的"新建目录"功能：Web 面板按设计不提供该入口，
// 本方法只服务于目录上传时的冲突探测。
func (s *Service) Mkdir(dirRel, name string) error {
	if !validFileName(name) {
		return ErrInvalid
	}
	dirAbs, dirN, err := s.res.Resolve(dirRel)
	if err != nil {
		return err
	}
	// 基准目录的存在性先于上传许可判定：目标不存在时统一返回 ErrNotFound，
	// 而不是因为位置不在白名单内被误报为禁止。
	if info, err := os.Stat(dirAbs); err != nil || !info.IsDir() {
		return ErrNotFound
	}
	if !s.res.CanUploadDir(dirN) {
		return ErrForbidden
	}
	abs, n, err := s.res.Resolve(joinRel(dirN, name))
	if err != nil {
		return err
	}
	// 只读判定先于重名判定：只读文件名不允许被目录占位。
	// 只读规则只命中 home 根下的 bootstrap.yaml/config.yaml/env.yaml，而根已被
	// 上面的 CanUploadDir 挡掉，因此这里目前不可达，仅作防御——只读名单若日后扩展到
	// 子目录，顺序仍然正确。
	if s.res.ReadOnly(n) {
		return ErrReadOnly
	}
	if _, err := os.Lstat(abs); err == nil {
		return ErrExists
	}
	if err := os.Mkdir(abs, 0o755); err != nil {
		if os.IsExist(err) {
			return ErrExists
		}
		return ErrInvalid
	}
	return nil
}

// UploadTarget 校验上传请求（白名单、大小、路径合法性、重名），
// 返回可直接写入的目标绝对路径；实际落盘由 handler 完成。
// relpath 是相对基准目录 dirRel 的路径，可含 "/" 以支持目录上传，
// 每一段都须是合法名称；不存在的中间目录会按需创建。
//
// 创建中间目录是不可回滚的副作用：调用方拿到路径后落盘失败（handler 返回 500），
// 或者只调用本函数取路径而根本没写文件，已建出的中间目录都会留在磁盘上，
// 没有任何清理逻辑。这是有意为之——同一目录树并发上传时清理反而危险。
func (s *Service) UploadTarget(dirRel, relpath string, size int64) (string, error) {
	if size > MaxUploadSize {
		return "", ErrTooLarge
	}
	if relpath == "" {
		return "", ErrInvalid
	}
	for _, seg := range strings.Split(relpath, "/") {
		if !validFileName(seg) {
			return "", ErrInvalid // 任一段含非法字符或为 "." / ".." 即拒绝
		}
	}
	dirAbs, dirN, err := s.res.Resolve(dirRel)
	if err != nil {
		return "", err
	}
	// 基准目录的存在性必须在 MkdirAll 之前单独确认：多段 relpath 下
	// filepath.Dir(abs) 指向的是中间目录，若顺序颠倒，MkdirAll 会把不存在的
	// 基准目录一并造出来，404 就丢了。它先于上传许可判定，使不存在的目标
	// 统一返回 ErrNotFound。
	if info, err := os.Stat(dirAbs); err != nil || !info.IsDir() {
		return "", ErrNotFound
	}
	// 上传基准目录的规则取决于上传形态：目录上传（relpath 含 "/"）只允许
	// plugins/<name> 下，单文件上传用文件规则（见 Resolver.CanUploadFile）。
	if strings.Contains(relpath, "/") {
		if !s.res.CanUploadDir(dirN) {
			return "", ErrForbidden
		}
	} else if !s.res.CanUploadFile(dirN) {
		return "", ErrForbidden
	}
	abs, n, err := s.res.Resolve(joinRel(dirN, relpath))
	if err != nil {
		return "", err
	}
	if s.res.ReadOnly(n) {
		return "", ErrReadOnly
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		// 权限不足、磁盘写满、路径过长等系统层原因；中间段与已存在文件同名
		// 的情况走不到这里，Resolve 的 verifyReal 会先按 ErrNotFound 拦下。
		return "", ErrInvalid
	}
	if _, err := os.Lstat(abs); err == nil {
		return "", ErrExists
	}
	return abs, nil
}
