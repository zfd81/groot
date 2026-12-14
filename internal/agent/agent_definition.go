package agent

import (
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// AgentDefinition 是 agent.md 解析后的 Agent 定义。
type AgentDefinition struct {
	Description string
	Model       string
	Agents      *[]string // nil = 字段省略（全部）；非 nil 空切片 = 不委派（含写了键但值留空）
	Instruction string    // frontmatter 之后的正文
}

// agentFrontmatter 是 agent.md 的 YAML frontmatter。
// Agents 保留原始节点，用来区分「字段省略」「值留空」与「列表」。
type agentFrontmatter struct {
	Description string    `yaml:"description"`
	Model       string    `yaml:"model"`
	Agents      yaml.Node `yaml:"agents"`
}

// delegates 把 agents 节点解析为可委派名单：
// 字段省略返回 nil；写了键但值留空（YAML null）与空列表一样返回非 nil 的空切片。
func (fm agentFrontmatter) delegates() (*[]string, error) {
	if fm.Agents.Kind == 0 {
		return nil, nil
	}
	list := []string{}
	if fm.Agents.ShortTag() == "!!null" {
		return &list, nil
	}
	if err := fm.Agents.Decode(&list); err != nil {
		return nil, err
	}
	return &list, nil
}

var errNoFrontmatter = errors.New("缺少 frontmatter（文件必须以独立的 --- 行开头）")

// parseAgentDefinition 严格解析：必须有合法 frontmatter，description 非空。
func parseAgentDefinition(raw []byte) (AgentDefinition, error) {
	def, err := decodeAgentDefinition(raw)
	if err != nil {
		return AgentDefinition{}, err
	}
	if strings.TrimSpace(def.Description) == "" {
		return AgentDefinition{}, errors.New("description 必填且不能为空")
	}
	return def, nil
}

// ValidateDefinition 校验一份 agent.md 的原始内容：必须有合法 frontmatter，description 非空。
// 供导入流程校验 Agent 定义。
func ValidateDefinition(raw []byte) error {
	_, err := parseAgentDefinition(raw)
	return err
}

// parseMainAgentDefinition 供 groot 使用，总是返回可用定义。
// 无 frontmatter、frontmatter 未闭合或 YAML 非法时整个文件作为 Instruction、
// 其余字段取省略值；后两种情况同时返回非 nil 的 error 供记日志。
func parseMainAgentDefinition(raw []byte) (AgentDefinition, error) {
	def, err := decodeAgentDefinition(raw)
	if err == nil {
		return def, nil
	}
	whole := AgentDefinition{Instruction: string(raw)}
	if errors.Is(err, errNoFrontmatter) {
		return whole, nil
	}
	return whole, err
}

// decodeAgentDefinition 拆出 frontmatter 与正文并解码 YAML，不校验 description。
func decodeAgentDefinition(raw []byte) (AgentDefinition, error) {
	fmText, body, err := splitAgentFrontmatter(string(raw))
	if err != nil {
		return AgentDefinition{}, err
	}
	var fm agentFrontmatter
	if err := yaml.Unmarshal([]byte(fmText), &fm); err != nil {
		return AgentDefinition{}, fmt.Errorf("frontmatter YAML 非法: %w", err)
	}
	delegates, err := fm.delegates()
	if err != nil {
		return AgentDefinition{}, fmt.Errorf("frontmatter YAML 非法: %w", err)
	}
	return AgentDefinition{
		Description: fm.Description,
		Model:       fm.Model,
		Agents:      delegates,
		Instruction: body,
	}, nil
}

// splitAgentFrontmatter 按独立的 --- 行拆分 frontmatter 与正文。
// 首行不是 --- 返回 errNoFrontmatter；找不到闭合的 --- 行返回未闭合错误。
// 正文去掉闭合行之后的前导换行。
func splitAgentFrontmatter(s string) (frontmatter, body string, err error) {
	first, rest, _ := strings.Cut(s, "\n")
	if !isFrontmatterFence(first) {
		return "", "", errNoFrontmatter
	}
	for offset := 0; offset < len(rest); {
		line, after, found := strings.Cut(rest[offset:], "\n")
		if isFrontmatterFence(line) {
			return rest[:offset], strings.TrimLeft(after, "\r\n"), nil
		}
		if !found {
			break
		}
		offset += len(line) + 1
	}
	return "", "", errors.New("frontmatter 未闭合（缺少结束的 --- 行）")
}

func isFrontmatterFence(line string) bool {
	return strings.TrimRight(line, " \t\r") == "---"
}
