package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/zfd81/groot/internal/agentdir"
	"github.com/zfd81/groot/internal/config"
)

// InitFlags holds the parsed flags for the init command
type InitFlags struct {
}

// ParseInitFlags parses command line arguments for the init command
// args should be the arguments after "init" subcommand (e.g., ["-H", "/opt/groot"])
func ParseInitFlags(args []string) (*InitFlags, error) {
	flags := &InitFlags{}

	i := 0
	for i < len(args) {
		arg := args[i]

		switch arg {
		case "-h", "--help":
			PrintInitHelp()
			os.Exit(0)

		default:
			if strings.HasPrefix(arg, "-") {
				return nil, fmt.Errorf("unknown flag: %s", arg)
			}
			// Unknown positional argument
			return nil, fmt.Errorf("unexpected argument: %s", arg)
		}
		i++
	}

	return flags, nil
}

// PrintInitHelp prints the help message for the init command
func PrintInitHelp() {
	fmt.Println("用法: groot init [选项]")
	fmt.Println()
	fmt.Println("初始化 Groot 工作目录和配置文件")
	fmt.Println()
	fmt.Println("选项:")
	fmt.Println("  -h, --help        显示帮助")
	fmt.Println()
	fmt.Println("示例:")
	fmt.Println("  groot init                    # 初始化默认目录 ~/.groot")
}

// RunInit initializes the Groot working directory
func RunInit(homeDir string) error {
	fmt.Println("初始化 Groot 工作目录...")
	fmt.Println()

	// 创建工作目录根目录
	if err := createDir(homeDir, "工作目录", true); err != nil {
		return err
	}

	// 创建子目录：默认 Agent 的定义目录（agents/groot/ 及其 mcp/、skills/）与日志目录。
	// memory / schedules / cluster 等运行时数据在数据库（SQLite/MySQL/PG）中，不对应目录。
	// Python 插件布局（plugins/）由 `groot plugins init` 负责。
	grootDir := filepath.Join(agentdir.AgentsDir, agentdir.MainAgentName)
	subDirs := []string{
		grootDir,
		filepath.Join(grootDir, agentdir.MCPDir),
		filepath.Join(grootDir, agentdir.SkillsDir),
		"logs",
	}
	for _, dir := range subDirs {
		if err := createDir(filepath.Join(homeDir, dir), "目录 "+filepath.ToSlash(dir), false); err != nil {
			return err
		}
	}

	// 创建空的 agents/groot/agent.md（默认 Agent 的定义文件）
	if err := createGrootAgentMdFile(homeDir); err != nil {
		return err
	}

	// 创建配置文件 bootstrap.yaml（启动配置，默认全注释 → SQLite 本地模式）
	if err := createBootstrapFile(homeDir); err != nil {
		return err
	}

	fmt.Println()
	fmt.Println("初始化完成")
	fmt.Println()
	printNextSteps(homeDir)

	return nil
}

func createDir(path string, name string, isRoot bool) error {
	_, err := os.Stat(path)
	if err == nil {
		fmt.Printf("%s %s 已存在，跳过创建\n", name, shortenPath(path, isRoot))
		return nil
	}
	if !os.IsNotExist(err) {
		return fmt.Errorf("检查目录 %s 失败: %w", path, err)
	}

	if err := os.MkdirAll(path, 0755); err != nil {
		return fmt.Errorf("创建目录 %s 失败: %w", path, err)
	}

	fmt.Printf("%s %s 创建成功\n", name, shortenPath(path, isRoot))
	return nil
}

func shortenPath(path string, isRoot bool) string {
	if isRoot {
		home := os.Getenv("HOME")
		if home != "" && strings.HasPrefix(path, home) {
			return "~" + path[len(home):]
		}
	}
	return path
}

// createBootstrapFile 在 homeDir 写入 bootstrap.yaml；已存在则跳过，
// 避免覆盖用户已填好的数据库凭据。
// 0600：文件可能承载数据库凭据。JWT 签名密钥不在此文件中 ——
// 它由服务首次启动时生成并存入数据库配置表。
func createBootstrapFile(homeDir string) error {
	path := filepath.Join(homeDir, config.BootstrapFileName)

	_, err := os.Stat(path)
	if err == nil {
		fmt.Println("配置文件 bootstrap.yaml 已存在，跳过创建")
		return nil
	}
	if !os.IsNotExist(err) {
		return fmt.Errorf("检查配置文件失败: %w", err)
	}

	if err := os.WriteFile(path, []byte(config.GenerateBootstrapTemplate()), 0600); err != nil {
		return fmt.Errorf("创建配置文件失败: %w", err)
	}

	fmt.Println("配置文件 bootstrap.yaml 创建成功")
	return nil
}

// createGrootAgentMdFile 在 homeDir 下创建空的 agents/groot/agent.md；
// 已存在则跳过，避免覆盖用户自定义内容。
// 文件正文是默认 Agent 的系统提示词，任何预置说明都会成为模型的无效输入，
// 因此默认不写任何内容；用途说明放在 printNextSteps 的「下一步」提示里给用户看。
func createGrootAgentMdFile(homeDir string) error {
	rel := agentdir.AgentsDir + "/" + agentdir.MainAgentName + "/" + agentdir.DefinitionFile
	path := filepath.Join(homeDir, filepath.FromSlash(rel))

	_, err := os.Stat(path)
	if err == nil {
		fmt.Printf("%s 已存在，跳过创建\n", rel)
		return nil
	}
	if !os.IsNotExist(err) {
		return fmt.Errorf("检查 %s 失败: %w", rel, err)
	}

	if err := os.WriteFile(path, nil, 0644); err != nil {
		return fmt.Errorf("创建 %s 失败: %w", rel, err)
	}

	fmt.Printf("%s 创建成功\n", rel)
	return nil
}

func printNextSteps(homeDir string) {
	shortPath := shortenPath(homeDir, true)
	fmt.Println("下一步：")
	fmt.Println("  1. （可选）调整启动配置：服务端口、日志、数据库连接")
	fmt.Printf("     vim %s/bootstrap.yaml   # 默认全注释 → SQLite 本地模式\n", shortPath)
	fmt.Println("  2. 启动服务")
	fmt.Println("     groot")
	fmt.Println("  3. 打开 Web 界面，在设置面板中配置模型与其他业务项")
	fmt.Println("  4. （可选）编辑 agents/groot/agent.md，填写默认 Agent 的系统提示词；在 agents/ 下新建目录并写入 agent.md 即可新增 Agent")
	fmt.Printf("     vim %s/agents/groot/agent.md\n", shortPath)
	fmt.Println("  5. （可选）启用 Python 插件：groot plugins init")
}
