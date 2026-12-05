# 插件创建命令设计文档

## 一、功能设计

### 1.1 功能概述

`groot plugins create` 是 Groot 的 Python 插件脚手架命令。它在 `{GROOT_HOME}/plugins/` 下为指定的插件名创建一个可直接被 Groot 加载的插件骨架：`app/__init__.py`、`app/main.py`、`requirements.txt`。

插件名可以交互输入，也可以直接写在命令参数上。命令在创建前按 Python 插件的发现规则校验名称，创建后目录结构满足插件入口契约，重启 Groot 即可发现并托管该插件。

命令只负责生成骨架：不安装插件业务依赖，不修改全局配置 `plugin.yaml`，不重启 Groot，不生成 `README.md`、`models/` 等可选内容。

插件骨架的内容来自二进制内嵌模板，与 `groot plugins init` 写入 `{GROOT_HOME}/plugins/_template/` 的文件同源同内容。`_template/` 是供手工复制使用的副本；`create` 不读取磁盘上的 `_template/`，模板文件被修改不会影响新插件的内容，也不会让命令生成无法加载的插件。

### 1.2 能力清单

- 命令形态 `groot plugins create [插件名]`；不带插件名时交互提示 `插件名: ` 读取输入。
- 交互读取去掉首尾空白：空输入视为取消，打印 `已取消`，退出码 0；读取到 EOF 或收到中断同样取消。
- 参数模式：命令行给出插件名时不再提示。
- 名称校验：匹配 `^[a-z0-9][a-z0-9_-]*$`；不是保留名称 `healthz`；与现有插件目录不冲突（含 `-` 与 `_` 换算后相同的重名）；目标目录不存在。
- 交互模式校验失败时打印具体原因并重新提示，直到输入合法或取消。
- 参数模式校验失败时打印原因并以非 0 退出。
- 创建 `app/__init__.py`、`app/main.py`、`requirements.txt` 三个文件；目录权限 0755，文件权限 0644。
- 创建过程先写入 `plugins/` 下以点号开头的临时目录，写完后原子改名为插件目录；失败时删除临时目录，不留下半成品。
- 创建后用插件发现逻辑复核，确认新目录被判为有效插件；复核不通过时删除新建目录并报错。
- 创建成功时输出新建的文件清单、后续步骤（安装业务依赖、重启 Groot 生效、调用地址 `/plugins/<插件名>`）。
- 环境前置：`{GROOT_HOME}/plugins` 不存在或不是目录时报错，并提示先运行 `groot plugins init`。
- 共享虚拟环境 `.venv` 缺失时仍创建插件目录，但在输出中提示运行 `groot plugins init` 后插件才能启动。
- `groot plugins -h` 与主帮助列出 `create` 子命令；`groot plugins create -h` 打印该命令的帮助。
- README 命令行章节与插件开发手册的“创建插件”步骤更新为使用 `groot plugins create`。

### 1.3 设计细节

#### 1.3.1 命令形态与帮助

```
groot plugins create [插件名]
groot plugins create -h
groot plugins create --help
```

帮助文本：

```
用法: groot plugins create [插件名]

在 {GROOT_HOME}/plugins 下创建插件骨架（app/__init__.py、app/main.py、requirements.txt）
不带插件名时交互提示输入；校验失败会重新提示

插件名规则: ^[a-z0-9][a-z0-9_-]*$，且不能是保留名称 healthz

示例:
  groot plugins create              # 交互输入插件名
  groot plugins create word-count   # 直接创建 word-count
```

参数解析与现有子命令一致：`-h`/`--help` 打印帮助并退出 0；插件名只接受一个位置参数；未知 flag 或多于一个位置参数报错。

#### 1.3.2 执行流程

1. 解析参数，判断交互模式或参数模式。
2. 校验 `{GROOT_HOME}/plugins`：不存在或不是目录时报错 `插件环境未初始化: <路径> 不存在（请先运行 groot plugins init）`，退出码非 0。
3. 交互模式循环：
   - 打印 `插件名: ` 并读取一行；
   - 去掉首尾空白后为空：打印 `已取消`，退出码 0；
   - 名称校验失败：打印 `插件名无效: <原因>`，回到提示；
   - 校验通过：进入第 4 步。
4. 参数模式：校验失败直接返回错误，退出码非 0。
5. 调用 `plugin.CreatePlugin` 创建骨架，输出本次创建的文件（相对 `plugins/` 的路径）。
6. 调用插件发现逻辑复核 `{plugins}/<插件名>`：
   - 未被发现或 `Invalid` 非空：删除新建目录，报错退出；
   - 有效：打印 `插件 <插件名> 创建成功`。
7. 输出后续步骤：
   - 共享解释器存在时，给出在插件环境中安装业务依赖的提示（`groot plugins` 进入环境后 `cd <插件名>`，再按需执行 `pip install -r requirements.txt`）；
   - 共享解释器缺失时，先提示 `共享虚拟环境 .venv 缺失，运行 groot plugins init 后插件才能启动`；
   - 提示重启 Groot 生效，`/web/health` 的 `checks.plugins` 可查看插件状态；
   - 提示访问地址 `/plugins/<插件名>`。
8. 成功时退出码 0。

#### 1.3.3 名称校验

校验在 `internal/plugin` 中实现，复用发现逻辑已有的规则常量，不复制第二套规则：

- `pluginNamePattern`：`^[a-z0-9][a-z0-9_-]*$`。
- `reservedPluginNames`：`healthz`。
- 现有插件列表：调用 `Discover(pluginsDir, DefaultGlobalConfig())`，精确名与 `-` 换算为 `_` 后的名字都参与比较；现有目录即使被判为无效插件也占用名称，避免 `create` 造出与无效目录重名的插件。
- 目标路径 `{plugins}/<name>` 已存在（文件或目录）时拒绝。

错误原因使用可直接阅读的中文：

| 情况 | 原因 |
|---|---|
| 名称为空 | `插件名不能为空` |
| 不匹配规则 | `插件名 %q 不符合命名规则 %s` |
| 保留名称 | `插件名 %q 是保留名称（SDK 健康端点 /healthz）` |
| 精确重名 | `插件名 %q 与已有插件 %q 重名` |
| `-`/`_` 重名 | `插件名 %q 与已有插件 %q 重名（- 与 _ 换算后相同）` |
| 目标已存在 | `插件目录 %s 已存在` |

#### 1.3.4 创建与原子性

`plugin.CreatePlugin(pluginsDir, name string) ([]string, error)`：

1. 再次执行名称与目标校验，缩小与并发创建之间的竞态窗口。
2. 用 `os.MkdirTemp(pluginsDir, "."+name+".tmp-")` 创建临时目录。点号开头的目录不参与插件扫描，中途失败不会被服务当作插件。
3. 从嵌入模板写出 `app/__init__.py`、`app/main.py`、`requirements.txt`；不写磁盘上的 `_template/`。
4. `os.Rename` 临时目录为 `{plugins}/<name>`；目标在此期间已存在时返回 `插件目录 %s 已存在`。
5. `defer os.RemoveAll(tmp)` 保证任何失败路径都不残留临时目录。
6. 返回本次创建的文件绝对路径，供命令层打印。

嵌入模板的 `app/main.py` 首行说明改为通用表述（`插件入口：handle 是本插件唯一的处理函数。`），生成的插件里不出现“复制本目录”字样；`groot plugins init` 写入 `_template/` 的内容随之保持一致。

#### 1.3.5 创建后复核

用 `Discover` 扫描 `{plugins}` 并按名字查找新插件。`Invalid` 非空说明生成的骨架不满足入口契约，此时删除刚创建的目录并报错；删除失败时错误信息包含残留路径，交由使用者处理。

#### 1.3.6 错误处理与退出码

- 成功创建、交互取消：退出码 0。
- 插件环境未初始化、参数模式校验失败、创建失败、复核失败：退出码非 0，错误信息包含原因与可直接执行的后续命令。
- 交互模式下的校验失败不退出，重新提示。

#### 1.3.7 代码位置

- `internal/plugin/create.go`：`ValidateNewPluginName`、`CreatePlugin`、嵌入模板写入。
- `internal/plugin/create_test.go`：名称校验与创建的单元测试。
- `internal/cmd/plugins_create.go`：`ParsePluginsCreateFlags`、`RunPluginsCreate`、帮助文本。
- `internal/cmd/plugins_create_test.go`：交互循环、参数模式、环境前置与输出编排的测试，输入输出与文件系统通过参数注入。
- `cmd/groot/main.go`：`plugins create` 分发与主帮助。
- `internal/cmd/plugins.go`：`PrintPluginsHelp` 的子命令列表增加 `create`。
- `internal/plugin/template/_template/app/main.py`：首行说明改为通用表述。
- `README.md`、`docs/plugin-development.md`：创建插件的方式改为 `groot plugins create`，保留手工复制的说明。

#### 1.3.8 测试

`internal/plugin/create_test.go`：

- 合法名称创建出三个文件，内容与嵌入模板一致。
- 各类非法名称：空、大写、连字符开头、下划线开头、点号、空格、中文、含 `/`。
- 保留名称 `healthz` 被拒绝。
- 与现有插件精确重名、`-`/`_` 换算后重名被拒绝；与无效插件目录重名同样被拒绝。
- 目标已存在（目录、普通文件）被拒绝。
- 创建失败时临时目录被清理。
- 创建结果可被 `Discover` 判为有效插件。

`internal/cmd/plugins_create_test.go`：

- 交互模式：输入非法名后重新提示，输入合法名后创建成功。
- 交互模式：空输入取消，退出码 0。
- 参数模式：合法名直接创建，不读取标准输入。
- 参数模式：非法名非 0 退出。
- `plugins` 根目录缺失时给出初始化提示。
- `.venv` 缺失时仍创建并提示初始化。
- 帮助文本包含用法与示例。

## 二、迭代说明

### 2.1 与上一版差异

- 新增：`groot plugins create [插件名]` 命令，交互或参数式创建插件骨架。
- 新增：`internal/plugin/create.go` 的名称校验与创建能力，及配套单元测试。
- 调整：嵌入模板 `app/main.py` 的首行说明改为通用表述，`_template/` 副本内容同步变化。
- 调整：README 命令行章节与插件开发手册的“创建插件”步骤改为推荐 `groot plugins create`，手工复制 `_template/` 保留为备选。
- 不变：`groot plugins init` 仍创建 `_template/`；`create` 不读取磁盘模板，也不改动 `plugin.yaml`。

### 2.2 方案选择

- 目标目录：`{GROOT_HOME}/plugins/`（运行时插件目录）而非仓库根目录的 `plugins/`（源码目录）。前者是服务实际发现插件的位置，与 `plugins init`、`_template/` 同一套布局；后者属于源码管理，由开发者手工维护。
- 模板来源：只使用二进制内嵌模板。读取磁盘 `_template/` 或“内嵌优先、磁盘回退”都会让模板被修改时生成不可用骨架；内嵌模板随二进制发布、经过测试，是唯一可靠来源。代价是使用者自定义 `_template/` 不再影响 `create`，文档中明确说明两者关系。
- 校验位置：在 `internal/plugin` 导出校验函数并复用 `Discover`，而非在命令层另写规则。规则只有一处来源，命令建的目录与服务发现的判定必然一致。
- 交互失败处理：交互模式重新提示，参数模式直接报错。交互时重敲整条命令成本高；参数模式多用于脚本，需要确定的退出码与错误输出。
- 原子性：点号临时目录 + 改名。直接 `MkdirAll` 后逐个写文件，失败会留下缺少必需文件、被服务判为无效的目录。
- 环境缺失：`plugins` 根目录不存在时报错（未初始化时连目标位置都没有），`.venv` 缺失只提示不阻断（骨架本身有效，补齐环境后即可运行）。
- 不做：自动安装插件业务依赖（新骨架的 `requirements.txt` 只有注释，没有可安装内容，且依赖安装需要明确的网络与源配置）；自动写 `plugin.yaml` 权限映射（未列出的插件默认 `all`，需要细分时由使用者编辑）；自动重启 Groot（重启是使用者的决定）；生成 `README.md`、`models/` 等可选内容（模板契约只要求三个文件）。
