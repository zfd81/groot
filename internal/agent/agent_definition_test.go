package agent

import (
	"reflect"
	"testing"
)

func TestValidateDefinition(t *testing.T) {
	if err := ValidateDefinition([]byte("---\ndescription: d\n---\nbody")); err != nil {
		t.Errorf("合法定义不应报错: %v", err)
	}
	if err := ValidateDefinition([]byte("")); err == nil {
		t.Error("空定义应报错")
	}
	if err := ValidateDefinition([]byte("---\ndescription: \"\"\n---\n")); err == nil {
		t.Error("空 description 应报错")
	}
}

func TestParseAgentDefinition_ThreeStatesOfAgents(t *testing.T) {
	omitted, err := parseAgentDefinition([]byte("---\ndescription: 出行规划\nmodel: gpt-x\n---\n你是出行规划助手\n"))
	if err != nil {
		t.Fatalf("omitted: %v", err)
	}
	if omitted.Agents != nil {
		t.Errorf("省略 agents 应得到 nil, got %v", *omitted.Agents)
	}
	if omitted.Description != "出行规划" || omitted.Model != "gpt-x" || omitted.Instruction != "你是出行规划助手\n" {
		t.Errorf("字段不符: %+v", omitted)
	}

	list, err := parseAgentDefinition([]byte("---\ndescription: d\nagents: [a, b]\n---\nbody"))
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if list.Agents == nil || !reflect.DeepEqual(*list.Agents, []string{"a", "b"}) {
		t.Errorf("agents: [a, b] 应得到 [a b], got %v", list.Agents)
	}

	empty, err := parseAgentDefinition([]byte("---\ndescription: d\nagents: []\n---\nbody"))
	if err != nil {
		t.Fatalf("empty: %v", err)
	}
	if empty.Agents == nil {
		t.Fatal("agents: [] 应得到非 nil")
	}
	if len(*empty.Agents) != 0 {
		t.Errorf("agents: [] 应长度为 0, got %v", *empty.Agents)
	}
}

func TestParseAgentDefinition_RequiresFrontmatterAndDescription(t *testing.T) {
	cases := map[string]string{
		"无 frontmatter":   "你是助手\n",
		"空文件":             "",
		"未闭合":             "---\ndescription: d\n你是助手\n",
		"description 为空白": "---\ndescription: \"   \"\n---\nbody",
		"缺 description":   "---\nmodel: gpt-x\n---\nbody",
		"非法 YAML":         "---\ndescription: [unclosed\n---\nbody",
		"闭合行不是独立的 ---":    "---\ndescription: d\n---x\nbody",
	}
	for name, raw := range cases {
		if _, err := parseAgentDefinition([]byte(raw)); err == nil {
			t.Errorf("%s: 应返回错误", name)
		}
	}
}

func TestParseAgentDefinition_ScalarAgentsIsError(t *testing.T) {
	if _, err := parseAgentDefinition([]byte("---\ndescription: d\nagents: weather\n---\nbody")); err == nil {
		t.Fatal("agents: weather 应返回错误")
	}
}

func TestParseAgentDefinition_CRLFAndEmptyBody(t *testing.T) {
	def, err := parseAgentDefinition([]byte("---\r\ndescription: d\r\n---\r\n正文\r\n"))
	if err != nil {
		t.Fatalf("CRLF: %v", err)
	}
	if def.Description != "d" || def.Instruction != "正文\r\n" {
		t.Errorf("CRLF 解析不符: %+v", def)
	}

	def, err = parseAgentDefinition([]byte("---\ndescription: d\n---"))
	if err != nil {
		t.Fatalf("无正文: %v", err)
	}
	if def.Instruction != "" {
		t.Errorf("无正文时 Instruction 应为空, got %q", def.Instruction)
	}
}

func TestParseMainAgentDefinition_NoFrontmatter(t *testing.T) {
	def, err := parseMainAgentDefinition(nil)
	if err != nil {
		t.Fatalf("空文件 error 应为 nil: %v", err)
	}
	if !reflect.DeepEqual(def, AgentDefinition{}) {
		t.Errorf("空文件应得到空定义, got %+v", def)
	}

	const body = "你是 Groot。\n\n---\n\n分隔线之后的内容\n"
	def, err = parseMainAgentDefinition([]byte(body))
	if err != nil {
		t.Fatalf("纯正文 error 应为 nil: %v", err)
	}
	if def.Instruction != body {
		t.Errorf("Instruction 应等于全文, got %q", def.Instruction)
	}
	if def.Agents != nil || def.Description != "" || def.Model != "" {
		t.Errorf("其余字段应取省略值: %+v", def)
	}
}

func TestParseMainAgentDefinition_BrokenFrontmatterKeepsWholeFile(t *testing.T) {
	cases := map[string]string{
		"未闭合":     "---\nmodel: gpt-x\nagents: [a]\n你是 Groot\n",
		"非法 YAML": "---\nmodel: [unclosed\n---\n你是 Groot\n",
	}
	for name, raw := range cases {
		def, err := parseMainAgentDefinition([]byte(raw))
		if err == nil {
			t.Errorf("%s: error 应非 nil", name)
		}
		if def.Instruction != raw {
			t.Errorf("%s: Instruction 应等于全文, got %q", name, def.Instruction)
		}
		if def.Agents != nil || def.Model != "" || def.Description != "" {
			t.Errorf("%s: 其余字段应取省略值: %+v", name, def)
		}
	}
}

func TestParseMainAgentDefinition_ValidFrontmatterWithoutDescription(t *testing.T) {
	def, err := parseMainAgentDefinition([]byte("---\nmodel: gpt-x\nagents: [weather]\n---\n你是 Groot\n"))
	if err != nil {
		t.Fatalf("error 应为 nil: %v", err)
	}
	if def.Model != "gpt-x" {
		t.Errorf("model = %q", def.Model)
	}
	if def.Agents == nil || !reflect.DeepEqual(*def.Agents, []string{"weather"}) {
		t.Errorf("agents = %v", def.Agents)
	}
	if def.Description != "" || def.Instruction != "你是 Groot\n" {
		t.Errorf("字段不符: %+v", def)
	}
}

// agents 键写了但值留空（YAML null）时按「不委派」处理，不等同于省略该字段。
func TestParseAgentDefinition_NullAgentsMeansNoDelegation(t *testing.T) {
	for name, raw := range map[string]string{
		"值留空":  "---\ndescription: d\nagents:\n---\nbody",
		"波浪号":  "---\ndescription: d\nagents: ~\n---\nbody",
		"null": "---\ndescription: d\nagents: null\n---\nbody",
	} {
		def, err := parseAgentDefinition([]byte(raw))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if def.Agents == nil {
			t.Errorf("%s: agents 留空应得到非 nil 的空列表（不委派），got nil（等同省略）", name)
			continue
		}
		if len(*def.Agents) != 0 {
			t.Errorf("%s: agents 留空应长度为 0, got %v", name, *def.Agents)
		}
	}

	main, err := parseMainAgentDefinition([]byte("---\nagents:\n---\nbody"))
	if err != nil {
		t.Fatalf("groot: %v", err)
	}
	if main.Agents == nil || len(*main.Agents) != 0 {
		t.Errorf("groot 的 agents 留空同样应为不委派, got %v", main.Agents)
	}
}
