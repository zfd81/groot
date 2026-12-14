package agent

import (
	"path/filepath"
	"strings"
)

// hostPathRoot 是一个需要脱敏的宿主机根目录及其占位符。
type hostPathRoot struct{ path, placeholder string }

// maskHostPaths 把文本中的宿主机家目录与 Groot 工作目录前缀换成
// ~ 与 $GROOT_HOME。只处理这两个根，避免误伤 URL、代码片段等其它绝对路径。
// 先换家目录，再换 Groot 工作目录：后者位于家目录下时，第一轮已改写为 ~ 风格。
func maskHostPaths(text string) string {
	for _, r := range hostPathRoots() {
		text = replacePathRoot(text, r.path, r.placeholder)
	}
	return text
}

// hostPathRoots 返回待脱敏的根目录，按替换顺序排列。
func hostPathRoots() []hostPathRoot {
	return []hostPathRoot{
		{path: userHomeDir(), placeholder: "~"},
		{path: grootHomeDir(), placeholder: "$GROOT_HOME"},
	}
}

// replacePathRoot 把文本中位于 root 之下的路径前缀替换为 placeholder。
// 命中要求 root 后是路径分隔符、字符串结尾或非路径段延续字符，
// 因此 /Users/bonc2 这类同前缀的兄弟路径不会被误替换。
// root 为空、为 "/" 或不是绝对路径时原样返回。
func replacePathRoot(text, root, placeholder string) string {
	root = strings.TrimRight(root, `/\`)
	if root == "" || !filepath.IsAbs(root) {
		return text
	}
	var b strings.Builder
	offset := 0
	for {
		i := strings.Index(text[offset:], root)
		if i < 0 {
			b.WriteString(text[offset:])
			return b.String()
		}
		i += offset
		end := i + len(root)
		var next byte
		if end < len(text) {
			next = text[end]
		}
		b.WriteString(text[offset:i])
		// 位置 i 始终基于原文，链接判定才能跨越此前已处理的片段，
		// 同一条链接里出现多次根路径时不会被拆断。
		if !insideHTTPURL(text, i) && isPathRootBoundary(next) {
			b.WriteString(placeholder)
		} else {
			b.WriteString(root)
		}
		offset = end
	}
}

// insideHTTPURL 判断匹配位置是否位于 http(s) 链接内：沿当前 token 向左
// 找空白或引号、括号等分隔符，token 内出现 http:// 或 https:// 即视为链接。
// 链接里的同名子串不替换，避免把可点击地址改写坏；其余 scheme（含 file://）
// 仍按路径处理，宿主机路径不因 scheme 差异而漏出。
func insideHTTPURL(text string, i int) bool {
	start := i
	for start > 0 && !isTokenDelimiter(text[start-1]) {
		start--
	}
	token := strings.ToLower(text[start:i])
	return strings.Contains(token, "http://") || strings.Contains(token, "https://")
}

// isTokenDelimiter 判断字符是否把一个 token 与相邻 token 分开。
func isTokenDelimiter(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\r', '"', '\'', '`', '<', '>', '(', ')', '[', ']', '{', '}', ',', ';':
		return true
	}
	return false
}

// isPathRootBoundary 判断根后面的字符是否标志一次有效命中：
// 字符串结尾、路径分隔符、以及不属于路径段延续字符的标点都是边界；
// 字母、数字、_、-、.、~、% 与非 ASCII 字节视为同一路径段的延续。
func isPathRootBoundary(next byte) bool {
	if next == 0 || next == '/' || next == '\\' {
		return true
	}
	if next >= 0x80 {
		return false
	}
	if next >= 'a' && next <= 'z' || next >= 'A' && next <= 'Z' || next >= '0' && next <= '9' {
		return false
	}
	switch next {
	case '_', '-', '.', '~', '%':
		return false
	}
	return true
}
