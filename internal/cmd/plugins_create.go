package cmd

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/zfd81/groot/internal/plugin"
)

// PluginsCreateFlags holds the parsed flags for the "plugins create" command.
type PluginsCreateFlags struct {
	Name string // 插件名；为空时进入交互模式
}

// PluginsCreateOptions controls RunPluginsCreate.
type PluginsCreateOptions struct {
	In  io.Reader // 交互输入来源；为 nil 时读取 os.Stdin
	Out io.Writer // 运行输出目标；为 nil 时写入 os.Stdout
}

// ParsePluginsCreateFlags parses command line arguments for the "plugins create" command.
func ParsePluginsCreateFlags(args []string) (*PluginsCreateFlags, error) {
	flags := &PluginsCreateFlags{}
	hasName := false

	for _, arg := range args {
		switch {
		case arg == "-h" || arg == "--help":
			PrintPluginsCreateHelp()
			os.Exit(0)
		case strings.HasPrefix(arg, "-"):
			return nil, fmt.Errorf("unknown flag: %s", arg)
		default:
			if hasName {
				return nil, fmt.Errorf("unexpected argument: %s", arg)
			}
			if arg == "" {
				return nil, fmt.Errorf("插件名不能为空")
			}
			flags.Name = arg
			hasName = true
		}
	}

	return flags, nil
}

// PrintPluginsCreateHelp prints the help message for the "plugins create" command.
func PrintPluginsCreateHelp() {
	fmt.Println("用法: groot plugins create [插件名]")
	fmt.Println()
	fmt.Println("在 {GROOT_HOME}/plugins 下创建插件骨架（app/__init__.py、app/main.py、requirements.txt）")
	fmt.Println("不带插件名时交互提示输入；校验失败会重新提示")
	fmt.Println()
	fmt.Println("插件名规则: ^[a-z0-9][a-z0-9_-]*$，且不能是保留名称 healthz")
	fmt.Println()
	fmt.Println("示例:")
	fmt.Println("  groot plugins create              # 交互输入插件名")
	fmt.Println("  groot plugins create word-count   # 直接创建 word-count")
}

// RunPluginsCreate 在 {GROOT_HOME}/plugins 下创建插件骨架并复核发现结果。
// 不带插件名时在 In 上交互提示，校验失败重新提示；空输入或 EOF 视为取消。
func RunPluginsCreate(homeDir string, flags *PluginsCreateFlags, opts PluginsCreateOptions) error {
	in := opts.In
	if in == nil {
		in = os.Stdin
	}
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}

	pluginsDir := plugin.PluginsDir(homeDir)
	info, err := os.Stat(pluginsDir)
	switch {
	case os.IsNotExist(err):
		return fmt.Errorf("插件环境未初始化: %s 不存在（请先运行 groot plugins init）", pluginsDir)
	case err != nil:
		return fmt.Errorf("检查插件目录 %s 失败: %w", pluginsDir, err)
	case !info.IsDir():
		return fmt.Errorf("插件目录 %s 不是目录（请检查配置，或运行 groot plugins init）", pluginsDir)
	}

	name := flags.Name
	if name == "" {
		scanner := bufio.NewScanner(in)
		cancelled := false
		for {
			fmt.Fprint(out, "插件名: ")
			if !scanner.Scan() {
				if err := scanner.Err(); err != nil {
					return fmt.Errorf("读取插件名失败: %w", err)
				}
				cancelled = true
				break
			}
			name = strings.TrimSpace(scanner.Text())
			if name == "" {
				cancelled = true
				break
			}
			if err := plugin.ValidateNewPluginName(pluginsDir, name); err != nil {
				fmt.Fprintf(out, "插件名无效: %v\n", err)
				continue
			}
			break
		}
		if cancelled {
			fmt.Fprintln(out, "已取消")
			return nil
		}
	} else if err := plugin.ValidateNewPluginName(pluginsDir, name); err != nil {
		return err
	}

	paths, err := plugin.CreatePlugin(pluginsDir, name)
	if err != nil {
		return err
	}
	for _, p := range paths {
		rel, relErr := filepath.Rel(pluginsDir, p)
		if relErr != nil {
			rel = p
		}
		fmt.Fprintf(out, "创建 %s\n", filepath.ToSlash(rel))
	}

	discovered := plugin.Discover(pluginsDir, plugin.DefaultGlobalConfig())
	issue := "未在插件列表中发现"
	for i := range discovered {
		if discovered[i].Name == name {
			issue = discovered[i].Invalid
			break
		}
	}
	if issue != "" {
		if rmErr := os.RemoveAll(filepath.Join(pluginsDir, name)); rmErr != nil {
			return fmt.Errorf("插件 %s 创建后复核未通过（%s），删除新建目录失败，请手动删除 %s: %v", name, issue, filepath.Join(pluginsDir, name), rmErr)
		}
		return fmt.Errorf("插件 %s 创建后复核未通过（%s），已删除新建目录", name, issue)
	}

	fmt.Fprintf(out, "插件 %s 创建成功\n", name)

	if _, err := os.Stat(plugin.InterpreterPath(pluginsDir)); err != nil {
		fmt.Fprintln(out, "共享虚拟环境 .venv 缺失，运行 groot plugins init 后插件才能启动")
	}

	fmt.Fprintln(out, "后续步骤:")
	fmt.Fprintf(out, "  1. 安装业务依赖: groot plugins 进入插件环境后执行 cd %s && pip install -r requirements.txt\n", name)
	fmt.Fprintln(out, "  2. 重启 Groot 使插件生效（可在 /web/health 的 checks.plugins 查看状态）")
	fmt.Fprintf(out, "  3. 调用地址: /plugins/%s\n", name)

	return nil
}
