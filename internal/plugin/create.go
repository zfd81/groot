package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PluginNameConflicts 报告 pluginsDir 下是否已有插件与 name 重名（目录名相同，或
// 把 - 换成 _ 后相同）。目录名等于 except 的插件被忽略，便于重命名时排除源插件
// 自身。pluginsDir 不存在时视为无冲突。
func PluginNameConflicts(pluginsDir, name, except string) bool {
	_, _, conflicted := findPluginNameConflict(pluginsDir, name, except)
	return conflicted
}

// findPluginNameConflict 返回与 name 冲突的已有插件名，以及该冲突是否仅为 -/_ 换算
// 后的重名。没有冲突时 conflicted 为 false。
func findPluginNameConflict(pluginsDir, name, except string) (existing string, normalized, conflicted bool) {
	normalizedName := strings.ReplaceAll(name, "-", "_")
	for _, p := range Discover(pluginsDir, DefaultGlobalConfig()) {
		if p.Name == except {
			continue
		}
		if p.Name == name {
			return p.Name, false, true
		}
		if strings.ReplaceAll(p.Name, "-", "_") == normalizedName {
			return p.Name, true, true
		}
	}
	return "", false, false
}

// ValidateNewPluginName 校验 name 是否可以作为 pluginsDir 下新插件目录的名称。
// 校验通过返回 nil；失败返回可读的中文原因。插件名需符合 pluginNamePattern，
// 不能是 SDK 保留名称，不能与已有插件重名（含 -/_ 换算后相同），且 pluginsDir
// 下不能已存在同名文件或目录。
func ValidateNewPluginName(pluginsDir, name string) error {
	if name == "" {
		return fmt.Errorf("插件名不能为空")
	}
	if !ValidPluginName(name) {
		if _, reserved := reservedPluginNames[name]; reserved {
			return fmt.Errorf("插件名 %q 是保留名称（SDK 健康端点 /healthz）", name)
		}
		return fmt.Errorf("插件名 %q 不符合命名规则 %s", name, pluginNamePattern)
	}
	if PluginNameConflicts(pluginsDir, name, "") {
		existing, normalized, _ := findPluginNameConflict(pluginsDir, name, "")
		if normalized {
			return fmt.Errorf("插件名 %q 与已有插件 %q 重名（- 与 _ 换算后相同）", name, existing)
		}
		return fmt.Errorf("插件名 %q 与已有插件 %q 重名", name, existing)
	}

	path := filepath.Join(pluginsDir, name)
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("插件目录 %s 已存在", path)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("检查插件目录 %s 失败: %w", path, err)
	}
	return nil
}

// CreatePlugin 在 pluginsDir 下创建名为 name 的插件目录，内容全部来自嵌入模板。
// 返回新建文件的绝对路径，顺序为 app/__init__.py、app/main.py、requirements.txt。
func CreatePlugin(pluginsDir, name string) ([]string, error) {
	absDir, err := filepath.Abs(pluginsDir)
	if err != nil {
		return nil, fmt.Errorf("解析插件目录 %s 的绝对路径失败: %w", pluginsDir, err)
	}
	pluginsDir = absDir
	target := filepath.Join(pluginsDir, name)
	if err := ValidateNewPluginName(pluginsDir, name); err != nil {
		return nil, err
	}

	tmp, err := os.MkdirTemp(pluginsDir, "."+name+".tmp-")
	if err != nil {
		return nil, fmt.Errorf("在 %s 下创建临时目录失败: %w", pluginsDir, err)
	}
	defer os.RemoveAll(tmp)
	if err := os.Chmod(tmp, 0o755); err != nil {
		return nil, fmt.Errorf("设置临时目录权限失败: %w", err)
	}

	rels := []string{"app/__init__.py", "app/main.py", "requirements.txt"}
	paths := make([]string, 0, len(rels))
	for _, rel := range rels {
		data, err := assets.ReadFile("template/_template/" + rel)
		if err != nil {
			return nil, fmt.Errorf("读取嵌入模板 %s 失败: %w", rel, err)
		}
		dst := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, fmt.Errorf("创建插件骨架目录失败（临时目录将自动清理）: %w", err)
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return nil, fmt.Errorf("写入插件骨架 %s 失败（临时目录将自动清理）: %w", filepath.ToSlash(rel), err)
		}
		paths = append(paths, filepath.Join(target, filepath.FromSlash(rel)))
	}

	if err := os.Rename(tmp, target); err != nil {
		if _, statErr := os.Stat(target); statErr == nil {
			return nil, fmt.Errorf("插件目录 %s 已存在", target)
		}
		return nil, fmt.Errorf("创建插件目录 %s 失败: %w", target, err)
	}
	return paths, nil
}
