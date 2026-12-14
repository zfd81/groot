package plugin

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// pluginConfigName 是插件全局配置在插件目录下的文件名。
const pluginConfigName = "plugin.yaml"

// MigratePermission 把 pluginsDir/plugin.yaml 中 permission 映射里 oldName 的键改名
// 为 newName。plugin.yaml 不存在、没有 permission 键或 permission 中没有 oldName
// 时不做修改并返回 nil。newName 已存在时删除 oldName 键、保留 newName 原有的值。
// YAML 损坏时返回错误。
func MigratePermission(pluginsDir, oldName, newName string) error {
	if oldName == newName {
		return nil
	}
	return updatePermission(pluginsDir, func(perm *yaml.Node) bool {
		oldIndex := mappingIndex(perm, oldName)
		if oldIndex < 0 {
			return false
		}
		if newIndex := mappingIndex(perm, newName); newIndex >= 0 {
			perm.Content = append(perm.Content[:oldIndex], perm.Content[oldIndex+2:]...)
			return true
		}
		perm.Content[oldIndex].Value = newName
		return true
	})
}

// RemovePermission 删除 pluginsDir/plugin.yaml 中 permission 映射里 name 的键。
// plugin.yaml 不存在、没有 permission 键或没有 name 键时不做修改并返回 nil。
// YAML 损坏时返回错误。
func RemovePermission(pluginsDir, name string) error {
	return updatePermission(pluginsDir, func(perm *yaml.Node) bool {
		index := mappingIndex(perm, name)
		if index < 0 {
			return false
		}
		perm.Content = append(perm.Content[:index], perm.Content[index+2:]...)
		return true
	})
}

// updatePermission 读取 plugin.yaml，定位 permission 映射并交给 mutate 修改；mutate
// 返回 false 表示无需写回。直接编辑 yaml.Node 树以保留原文件的注释与无关键。
func updatePermission(pluginsDir string, mutate func(perm *yaml.Node) bool) error {
	path := filepath.Join(pluginsDir, pluginConfigName)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("读取插件配置 %s 失败: %w", path, err)
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("解析插件配置 %s 失败: %w", path, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	permissionIndex := mappingIndex(root, "permission")
	if permissionIndex < 0 {
		return nil
	}
	perm := root.Content[permissionIndex+1]
	if perm.Kind != yaml.MappingNode || !mutate(perm) {
		return nil
	}

	out, err := yaml.Marshal(&doc)
	if err != nil {
		return fmt.Errorf("序列化插件配置 %s 失败: %w", path, err)
	}
	return writeFileAtomic(path, out)
}

// mappingIndex 返回 mapping 节点中 key 的索引（键值对中键节点的下标），未找到返回 -1。
func mappingIndex(mapping *yaml.Node, key string) int {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return -1
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return i
		}
	}
	return -1
}

// writeFileAtomic 先写入同目录临时文件再重命名替换 path，避免中途失败留下半截文件。
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".plugin.yaml.tmp-")
	if err != nil {
		return fmt.Errorf("创建临时配置文件失败: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return fmt.Errorf("设置临时配置文件权限失败: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("写入临时配置文件失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭临时配置文件失败: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("替换插件配置 %s 失败: %w", path, err)
	}
	return nil
}
