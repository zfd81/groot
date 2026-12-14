package agent

import (
	"strings"
	"testing"
)

// 前缀替换的边界规则：只有路径分隔符或非路径段延续字符才算命中，
// 同名前缀的兄弟目录保持原样，多次出现全部替换。
func TestReplacePathRoot(t *testing.T) {
	tests := []struct {
		name        string
		text, root  string
		placeholder string
		want        string
	}{
		{"家目录下的路径", "读取 /Users/tester/a 失败", "/Users/tester", "~", "读取 ~/a 失败"},
		{"恰好是根", "home=/Users/tester", "/Users/tester", "~", "home=~"},
		{"多次出现", "/Users/tester/a 与 /Users/tester/b", "/Users/tester", "~", "~/a 与 ~/b"},
		{"根后接引号", `"/Users/tester/x"`, "/Users/tester", "~", `"~/x"`},
		{"根后接换行", "/Users/tester\nnext", "/Users/tester", "~", "~\nnext"},
		{"根后接反斜杠", `/Users/tester\x`, "/Users/tester", "~", `~\x`},
		{"同前缀的兄弟用户", "/Users/tester2/a", "/Users/tester", "~", "/Users/tester2/a"},
		{"同前缀的备份路径", "/Users/tester.bak", "/Users/tester", "~", "/Users/tester.bak"},
		{"根为空", "/Users/tester/a", "", "~", "/Users/tester/a"},
		{"根为斜杠", "/Users/tester/a", "/", "~", "/Users/tester/a"},
		{"相对根不处理", "x/.groot/y", ".groot", "~", "x/.groot/y"},
		{"链接内多次出现不破坏链接", "see https://a.com/Users/tester/x/Users/tester/y", "/Users/tester", "~", "see https://a.com/Users/tester/x/Users/tester/y"},
		{"无命中", "nothing here", "/Users/tester", "~", "nothing here"},
		{"Groot 工作目录占位", "at /opt/groot/x", "/opt/groot", "$GROOT_HOME", "at $GROOT_HOME/x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := replacePathRoot(tt.text, tt.root, tt.placeholder); got != tt.want {
				t.Errorf("replacePathRoot(%q, %q) = %q, want %q", tt.text, tt.root, got, tt.want)
			}
		})
	}
}

// 家目录写作 ~；Groot 工作目录不在家目录下时写作 $GROOT_HOME；
// URL 与同前缀兄弟路径保持原样。
func TestMaskHostPaths(t *testing.T) {
	t.Setenv("HOME", "/Users/tester")

	t.Run("Groot 工作目录未设置时落在家目录规则里", func(t *testing.T) {
		t.Setenv("GROOT_HOME", "")
		got := maskHostPaths("读取 /Users/tester/.groot/agents/a/skills/s 失败")
		want := "读取 ~/.groot/agents/a/skills/s 失败"
		if got != want {
			t.Errorf("maskHostPaths = %q, want %q", got, want)
		}
	})

	t.Run("Groot 工作目录在家目录之外", func(t *testing.T) {
		t.Setenv("GROOT_HOME", "/opt/groot")
		got := maskHostPaths("/Users/tester/x 与 /opt/groot/bootstrap.yaml")
		want := "~/x 与 $GROOT_HOME/bootstrap.yaml"
		if got != want {
			t.Errorf("maskHostPaths = %q, want %q", got, want)
		}
	})

	t.Run("file 链接不是 http 链接，仍脱敏", func(t *testing.T) {
		t.Setenv("GROOT_HOME", "")
		got := maskHostPaths("file:///Users/tester/x")
		if strings.Contains(got, "/Users/tester") {
			t.Errorf("file 链接泄露了宿主机路径: %q", got)
		}
	})

	t.Run("不含路径与 URL 保持原样", func(t *testing.T) {
		t.Setenv("GROOT_HOME", "")
		for _, text := range []string{
			"",
			"没有路径的普通结果",
			"https://example.com/Users/tester/x",
			"/Users/tester2/a",
		} {
			if got := maskHostPaths(text); got != text {
				t.Errorf("maskHostPaths(%q) = %q, want unchanged", text, got)
			}
		}
	})
}

// 脱敏后的文本不应再包含家目录或 Groot 工作目录的绝对前缀。
func TestMaskHostPaths_NoAbsoluteRootLeft(t *testing.T) {
	t.Setenv("HOME", "/Users/tester")
	t.Setenv("GROOT_HOME", "/opt/groot")
	got := maskHostPaths("a=/Users/tester/x b=/opt/groot/y c=/Users/tester")
	for _, leaked := range []string{"/Users/tester", "/opt/groot"} {
		if strings.Contains(got, leaked) {
			t.Errorf("仍包含宿主机绝对前缀 %q: %q", leaked, got)
		}
	}
}
