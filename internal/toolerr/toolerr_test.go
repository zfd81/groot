package toolerr

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNew_JSONRoundTrip(t *testing.T) {
	e := New(CodeToolExecutionError, "读取失败", "permission denied")
	var got map[string]string
	if err := json.Unmarshal([]byte(e.JSON()), &got); err != nil {
		t.Fatalf("JSON 不是合法对象: %v", err)
	}
	if got["type"] != EnvelopeType || got["code"] != CodeToolExecutionError ||
		got["message"] != "读取失败" || got["detail"] != "permission denied" {
		t.Fatalf("got %+v", got)
	}
	if parsed, ok := Parse(e.JSON()); !ok || parsed.Code != CodeToolExecutionError || parsed.Message != "读取失败" {
		t.Fatalf("Parse round trip failed: %+v ok=%v", parsed, ok)
	}
}

func TestNew_TruncatesDetail(t *testing.T) {
	detail := strings.Repeat("错", MaxDetailRunes+100)
	e := New(CodeToolUnavailable, "不可用", detail)
	if n := len([]rune(e.Detail)); n > MaxDetailRunes {
		t.Fatalf("detail runes = %d, want <= %d", n, MaxDetailRunes)
	}
	if !strings.Contains(e.Detail, "已截断") {
		t.Fatalf("detail 缺少截断标注: %q", e.Detail)
	}
}

func TestParse_RejectsForeignJSON(t *testing.T) {
	for _, s := range []string{`{"type":"other","code":"x"}`, `{"code":"tool_timeout"}`, `not json`, `""`} {
		if _, ok := Parse(s); ok {
			t.Errorf("Parse(%q) = ok, want false", s)
		}
	}
}
