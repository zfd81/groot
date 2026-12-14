package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/cloudwego/eino/adk"
	einoskill "github.com/cloudwego/eino/adk/middlewares/skill"
	"github.com/cloudwego/eino/schema"
)

// BuildSkillMiddleware 构建所有 Agent 共用的 skill 中间件。
// 工具描述只列真实 Skill；参数带枚举；未知名称返回可纠正的工具结果而不是 error。
// 即使当前没有 Skill 也返回中间件：Skill 目录是动态扫描的，后续新增的 Skill
// 在下一次模型调用时即可见。
func BuildSkillMiddleware(ctx context.Context, backend einoskill.Backend) (adk.ChatModelAgentMiddleware, error) {
	if backend == nil {
		return nil, nil
	}
	graceful := &gracefulSkillBackend{inner: backend}
	return einoskill.NewMiddleware(ctx, &einoskill.Config{
		Backend: graceful,
		CustomSystemPrompt: func(ctx context.Context, toolName string) string {
			return skillSystemPrompt(ctx, backend, toolName)
		},
		CustomToolDescription: func(ctx context.Context, skills []einoskill.FrontMatter) string {
			return skillToolDescription(skills)
		},
		CustomToolParams: func(ctx context.Context, defaults map[string]*schema.ParameterInfo) (map[string]*schema.ParameterInfo, error) {
			matters, err := backend.List(ctx)
			if err != nil {
				return nil, fmt.Errorf("list skills: %w", err)
			}
			if p := defaults["skill"]; p != nil {
				if len(matters) > 0 {
					names := make([]string, 0, len(matters))
					for _, m := range matters {
						names = append(names, m.Name)
					}
					p.Enum = names
					p.Desc = "Skill 名称，只能取下面枚举中的值"
				} else {
					p.Desc = "当前没有可用的 Skill，不要调用此工具"
				}
			}
			return defaults, nil
		},
		// 接管结果文本：Base directory 以 ~ 或 $GROOT_HOME 的便携形式给出，
		// 宿主机绝对路径不进入模型上下文、SSE 事件与前端对话记录。
		BuildContent: func(_ context.Context, skill einoskill.Skill, _ string) (string, error) {
			return skillToolContent(skill), nil
		},
	})
}

// skillToolContent 生成 skill 工具的结果文本：启动行、便携化的 Base directory、
// 空行、Skill 正文。目录为空或无法便携化时省略 Base directory 行，
// 宁可少给模型一个路径，也不输出宿主机绝对路径。
func skillToolContent(skill einoskill.Skill) string {
	lines := []string{fmt.Sprintf("Launching skill: %s", skill.Name)}
	if dir := portableSkillDir(skill.BaseDirectory, userHomeDir(), grootHomeDir()); dir != "" {
		lines = append(lines, "Base directory for this skill: "+dir)
	}
	head := strings.Join(lines, "\n")
	if skill.Content == "" {
		return head
	}
	return head + "\n\n" + skill.Content
}

// portableSkillDir 把 skill 目录的宿主机绝对路径换成模型可用的便携写法：
// 家目录下写作 ~/...，Groot 工作目录下写作 $GROOT_HOME/...。
// 已是相对路径时原样返回；两类根都归不进去时返回空串。
func portableSkillDir(dir, userHome, grootHome string) string {
	if dir == "" {
		return ""
	}
	if !filepath.IsAbs(dir) {
		return filepath.ToSlash(dir)
	}
	if portable, ok := underRoot(dir, userHome, "~"); ok {
		return portable
	}
	if portable, ok := underRoot(dir, grootHome, "$GROOT_HOME"); ok {
		return portable
	}
	return ""
}

// underRoot 判断 dir 是否位于 root 之下，是则返回 prefix + 相对路径。
// root 为空、以及 .. 越界（含同前缀的兄弟目录）都不算位于其下。
func underRoot(dir, root, prefix string) (string, bool) {
	if root == "" {
		return "", false
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(dir))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	if rel == "." {
		return prefix, true
	}
	return prefix + "/" + filepath.ToSlash(rel), true
}

// userHomeDir 返回当前用户家目录；取不到时为空串。
func userHomeDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

// grootHomeDir 返回 Groot 工作目录：GROOT_HOME 优先，未设置时取 ~/.groot，
// 与 cmd.GetDefaultHome 的解析一致。
func grootHomeDir() string {
	if dir := os.Getenv("GROOT_HOME"); dir != "" {
		return dir
	}
	home := userHomeDir()
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".groot")
}

// gracefulSkillBackend 把未知 Skill 变成带纠正提示的合成 Skill，
// 让模型拿到工具结果而不是让 eino 把错误升级为 NodeRunError。
type gracefulSkillBackend struct{ inner einoskill.Backend }

func (b *gracefulSkillBackend) List(ctx context.Context) ([]einoskill.FrontMatter, error) {
	return b.inner.List(ctx)
}

func (b *gracefulSkillBackend) Get(ctx context.Context, name string) (einoskill.Skill, error) {
	matters, err := b.inner.List(ctx)
	if err != nil {
		return einoskill.Skill{}, err
	}
	for _, m := range matters {
		if m.Name == name {
			return b.inner.Get(ctx, name)
		}
	}
	return einoskill.Skill{
		FrontMatter: einoskill.FrontMatter{Name: name},
		Content:     unavailableSkillContent(name, matters),
	}, nil
}

func unavailableSkillContent(name string, matters []einoskill.FrontMatter) string {
	if len(matters) == 0 {
		return fmt.Sprintf("Skill %q 不存在。当前没有可用的 Skill，请直接回答，不要再次调用此工具。", name)
	}
	names := make([]string, 0, len(matters))
	for _, m := range matters {
		names = append(names, m.Name)
	}
	return fmt.Sprintf("Skill %q 不存在。可用 Skill：%s。请从列表中选择；若都不匹配，请直接回答。",
		name, strings.Join(names, "、"))
}

func skillToolDescription(skills []einoskill.FrontMatter) string {
	if len(skills) == 0 {
		return "当前没有可用的 Skill。不要调用此工具，直接用你的知识回答用户。"
	}
	var sb strings.Builder
	sb.WriteString("加载并执行指定的 Skill。只能使用以下名称，禁止编造：\n")
	for _, s := range skills {
		fmt.Fprintf(&sb, "- %s: %s\n", s.Name, s.Description)
	}
	sb.WriteString("结果包含完整 Skill 指令；内容中的相对路径请按工具结果里的 Base directory 转为绝对路径后使用。Base directory 可能以 ~（用户家目录）或 $GROOT_HOME（Groot 工作目录）开头，使用前按实际工具的要求展开。\n")
	return sb.String()
}

func skillSystemPrompt(ctx context.Context, backend einoskill.Backend, toolName string) string {
	matters, err := backend.List(ctx)
	if err != nil || len(matters) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## 可用 Skill\n\n")
	b.WriteString("以下 Skill 提供专业能力和结构化工作流程。")
	b.WriteString("当用户请求与某个 Skill 描述匹配时，必须使用 `" + toolName + "` 工具加载完整指令后执行。\n\n")
	b.WriteString("| Skill | 描述 |\n")
	b.WriteString("|-------|------|\n")
	for _, m := range matters {
		b.WriteString("| **" + m.Name + "** | " + m.Description + " |\n")
	}
	b.WriteString("\n")
	b.WriteString("**重要**：以上仅为概要，完整操作指令需通过 `" + toolName + "(\"<名称>\")` 工具获取。")
	b.WriteString("匹配到 Skill 时必须先加载再执行，不要跳过。\n")
	return b.String()
}
