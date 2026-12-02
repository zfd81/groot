package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/adk"
	einoskill "github.com/cloudwego/eino/adk/middlewares/skill"
	"github.com/cloudwego/eino/schema"
)

// BuildSkillMiddleware 构建主 Agent 与子 Agent 共用的 skill 中间件。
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
	})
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
	sb.WriteString("结果包含完整 Skill 指令；内容中的相对路径请按工具结果里的 Base directory 转为绝对路径后使用。\n")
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
