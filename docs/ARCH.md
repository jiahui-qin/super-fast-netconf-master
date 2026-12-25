# lighty-go 架构与契约（ARCH）

- 状态：**第 1 轮：架构与地基**（契约冻结；实现为 stub）。
- 适用范围：`/root/netconf`（module `lighty-go`，Go 1.25）。
- 输入依据：`docs/research/lighty-map.md`、`docs/research/protocol-scope.md`、`docs/research/lighty-baseline.md`；`reference/lighty`（只读，抽查了 `NetconfBaseService.java`、`RestConfConfiguration.java`、`test-models@2018-01-19.yang`、示例 `Main.java`）。
- 权威性：**类型与接口签名以代码为准**（`internal/model`、`internal/api`），**语义与约束以本文为准**。改动 `internal/model` 或 `internal/api` 属于契约变更，必须同步修改本文并通知所有工作流。
- 一句话设计：一个静态 Go 二进制 = 手写 YANG 编译器 + 写时复制内存 datastore + 手写 XML/JSON codec + NETCONF over SSH 服务端 + RESTCONF HTTP 服务端；仅依赖标准库与 `golang.org/x/crypto/ssh`。

---

## 1. 目标与非目标

### 1.1 目标（硬性）

| 维度 | 目标 | 验证方式 |
|---|---|---|
| 冷启动到可服务 | **< 50 ms** | `METRIC startup_ms`（进程 spawn 到 stdout 出现 `LIGHTY READY`） |
| 常驻 RSS | **< 30 MB** | `METRIC rss_mb`（READY 后 250 ms 的 `/proc/<pid>/status` VmRSS） |
| 单二进制 | **< 15 MB** | `METRIC binary_mb`（`bin/lighty` 磁盘大小，默认 `go build`） |
| NETCONF 吞吐 | **万级到数万 rpc/s**（实际基准为准） | `METRIC netconf_rps`（`get-config` running，16 会话） |
| 易用性 | 单二进制 CLI + 约 5 行 SDK 启动 + 零外部运行时 | `cmd/lighty`、`pkg/lighty`、e2e |

设计原则：**最简单、最轻、最快**。不引入任何框架（HTTP 用 `net/http`，SSH 用 `x/crypto/ssh`，XML 用 `encoding/xml` 仅作词法辅助或手写，YANG 自己写）。不生成代码、不反射建模。任何超出本文 MVP 的能力必须显式标为 P1/P2。

### 1.2 MVP 能力范围（本项目的“完成”定义）

| 能力 | MVP 要求 | 优先级 | 本轮状态 |
|---|---|---|---|
| YANG 解析与 schema 编译 | YANG 1.0/1.1 核心（见 §7.2）；import/修订解析；错误可定位 | MVP | stub |
| 内存 datastore | running/candidate/startup；原子 commit/rollback；validate；discard；lock/unlock；数据校验 | MVP | stub |
| NETCONF over SSH 服务端 | hello、get、get-config、edit-config、copy-config、delete-config、lock、unlock、validate、commit、discard-changes、close-session、kill-session、get-schema | MVP | stub |
| NETCONF `<rpc>`（YANG RPC）与通知/订阅 | `RPCService`、RFC 5277 `create-subscription`、NETCONF stream | **P1** | 仅接口/事件类型 |
| RESTCONF HTTP 服务端 | RFC 8040 CRUD、JSON/XML、content/depth/fields/filter、错误模型、Basic 认证、yang-library | MVP | stub |
| RESTCONF rpc/action、YANG Patch、SSE/streams | `/operations/{rpc}`、action、RFC 8072、RFC 8040 SSE | **P1** | 仅接口/事件类型 |
| 单二进制 CLI | `serve` / `yang validate` / `version`（固定契约见 §11） | MVP | 参数/输出/退出码骨架已实现；业务返回 not implemented |
| 可嵌入 SDK | `lighty.Start(ctx, Config{...})` + `Close`（约 5 行） | MVP | 公共入口骨架 |
| 内置标准 YANG 模型与示例 | `models/std` + `models/examples` + `embed` | MVP | 目录与 embed 就位，YANG 文本待模型里程碑 |
| 基准 | `bash scripts/bench.sh` + 6 个 `METRIC`（§10） | MVP | harness/loadgen 骨架；harness 已用 dummy 自测；真实运行待组件 |

P1/P2 清单见 §9；**本轮只交付地基和契约，不实现任何协议/YANG/datastore 业务逻辑**（明确要求）。

### 1.3 非目标（明确不做）

- **Java / OSGi / Karaf / ODL / yangtools / MD-SAL / Pekko / Netty**：全部不引入。
- **集群 / HA / 多节点 / 分布式 datastore**（lighty 的 Pekko 集群、Helm 3 节点等）：MVP 单进程单节点。
- **gNMI、BGP、SNMP、OpenFlow、PCEP、AAA-RBAC/用户管理/Shiro/H2**：不在范围（lighty 仓库本身也没有 SNMP/OpenFlow）。
- **OpenAPI 文档/Explorer**、**call-home**、**NETCONF over TLS**、**confirmed-commit / cancel-commit**、**NMDA `get-data`/`edit-data`**、**YANG Push**、**schema mount**、**YIN 输入**、**完整 XPath 1.0**、**ACL/ACM**：P1/P2 或不做（见 §9）；架构上留接口，不作为 MVP 门槛。
- **持久化磁盘 datastore / 重启恢复**：本 MVP 三个 datastore 均内存态；重启后为空（`startup` 也是内存态）。见 §13。
- **operational/state 数据树**：MVP 不建 operational datastore；`config false` 节点不可写，也不产生数据实例（见 §6.6、§13）。
- **与 lighty Java 配置格式/ODL 模型（network-topology、netconf-node-topology 等）兼容**：不照搬；保留协议与数据语义。
- **CLI 配置文件（JSON）**：MVP 仅 flags；`--host-key` 是固定契约之外的唯一可选 flag。
- **Java binding / 代码生成**：运行时直接解析与编码。

### 1.4 与上游 lighty 的角色差异（重要）

调研（`docs/research/protocol-scope.md` §0.1）确认：上游 lighty 是 **RESTCONF 北向服务端 + NETCONF 南向客户端**，没有 NETCONF 服务端，也没有 `candidate/startup/commit/discard/get-schema` 实现。本项目按需求实现 **NETCONF 服务端（北向）+ RESTCONF 服务端（北向）+ YANG/datastore 共同底座**；NETCONF 客户端（南向）不在范围。`docs/research/protocol-scope.md` §5 的黑盒用例（N-*、R-*、Y-*、X-*）作为后续 e2e 验收来源。

---

## 2. 总览与模块边界

### 2.1 分层与依赖方向（严格单向）

```
                 cmd/lighty (CLI: serve / yang validate / version)
                        │
                        ▼
                  pkg/lighty (public SDK: Start/Close/Config/Version)
                        │
                        ▼
                 internal/server (装配、事件总线、认证、生命周期)
       ┌──────────┬─────┴─────┬──────────────┬──────────────┐
       ▼          ▼           ▼              ▼              ▼
 internal/yang internal/codec internal/datastore internal/netconf internal/restconf
       │          │           │              │              │
       └──────────┴─────┬─────┴──────────────┴──────────────┘
                        ▼
                  internal/api  (SchemaProvider / DataStore / Codec /
                                 Notifier+Subscription / RPCService / Authenticator / Services)
                        │
                        ▼
                  internal/model (QName/Value/Path/Schema/Node/Tree/Edit/Error/Event；仅 stdlib)
```

规则：

1. `internal/model` 与 `internal/api` **只依赖标准库**（`api` 只额外依赖 `model`；`api` 中的 `slog` 是标准库）。
2. `internal/yang`、`internal/datastore`、`internal/codec`、`internal/netconf`、`internal/restconf` **互不 import**，只 import `model` + `api` + 标准库（`netconf` 额外只允许 `golang.org/x/crypto/ssh`）。协议层不 import `codec` 具体实现，只使用 `api.Codec`。
3. 只有 `internal/server`（以及 `cmd/lighty` 的 `yang validate` 子命令）可以 import 具体实现包。
4. `pkg/lighty` 对外公开 API 不得在导出签名中出现 `internal/*` 类型（外部模块无法 import internal）；后续公开数据类型在 `pkg/lighty` 中声明或使用基本类型/别名。
5. 不允许为了“方便”新增共享包；若确需（如公共过滤工具），先更新本文的包所有权表。
6. 依赖：`go.mod` 直接依赖仅 `golang.org/x/crypto v0.55.0`（`ssh` 需要，选择支持 `go 1.25` 的最新版；最新 v0.62.0 要求 go 1.26，已避免）；`go mod tidy` 会列出间接 `golang.org/x/sys v0.47.0 // indirect`（来自 `x/crypto` 的 module 元数据）。`go.sum` 中的 `x/net`/`x/term`/`x/text` 仅是依赖图校验和，不参与构建。

### 2.2 包所有权

| 包 / 目录 | 所有者职责 | 允许 import（lighty-go） | 不负责 / 禁止 | 本轮状态 |
|---|---|---|---|---|
| `internal/model/` | 冻结共享类型：`QName`、`Value`、`Path`、`Schema`/`SchemaNode`/`Type`、`Node`/`Tree`/`Edit`、`Error`、`Event`、`Datastore`、`SessionID`、`Encoding`、`ContentFilter` | 无（仅 stdlib） | 任何业务逻辑、I/O、协议 | **已冻结**；含单元测试 |
| `internal/api/` | 冻结跨包接口与 `Services`：`SchemaProvider`、`DataStore`、`Codec`、`Notifier`/`Subscription`、`RPCService`、`Authenticator` | `model` | 具体实现、全局状态 | **已冻结** |
| `internal/yang/` | YANG 1.0/1.1 词法/语法/模块图/依赖闭包/grouping·uses·augment·typedef 展开/约束编译/`ModuleSetID`；实现 `api.SchemaProvider`；`Registry.Load(dirs...)` | `model`、`api`、`models`(embed)、stdlib | 数据树、编码、协议 | stub（`Load` 返回 not implemented） |
| `internal/datastore/` | 内存 running/candidate/startup 引擎（COW 快照）、原子 Edit/Replace/Clear/CopyConfig/Commit/Discard/Validate、校验、会话锁、变更事件发布；实现 `api.DataStore` | `model`、`api`、stdlib | YANG 解析、编解码、协议封装 | stub（含 `var _ api.DataStore`） |
| `internal/codec/` | RFC 7950 XML / RFC 7951 JSON 与 `model.Tree`/`Node` 互转；类型化值解析/规范化/格式化；RFC 8040 错误文档；实现 `api.Codec` | `model`、`api`、stdlib | 协议路由/信封、datastore、YANG 解析 | stub（含 `var _ api.Codec`） |
| `internal/netconf/` | NETCONF over SSH 服务端：传输、分帧、hello/能力、会话表、RPC 分发、锁定调用、错误封装、`get-schema`；P1：`<rpc>` 与通知 | `model`、`api`、`x/crypto/ssh`、stdlib | 数据校验、编解码细节、业务 RPC 实现 | stub（`Server`/`Config`，`Start` not implemented） |
| `internal/restconf/` | RESTCONF HTTP 服务端：发现、路由、CRUD、内容协商、查询参数（content/depth/fields/filter）、Basic 认证、错误映射；P1：operations/actions/SSE/YANG Patch | `model`、`api`、stdlib（`net/http`） | datastore、codec 细节 | stub（`Server`/`Config`） |
| `internal/server/` | 运行时装配：加载模型→codec→事件总线→认证→datastore→netconf/restconf；启动/关闭顺序；`Notifier` 实现与静态 `Authenticator` | `model`、`api` + 所有具体实现包 | 协议细节、YANG/数据逻辑 | stub（`New` 返回 not implemented） |
| `pkg/lighty/` | 公开 SDK：`Version`、`Config`、`Start(ctx, cfg)`、`Node.Close/NetconfAddr/RestconfAddr`；默认地址/凭据常量 | `internal/server`、stdlib（后续可加 `internal/model` 等） | 业务逻辑 | 骨架（Start 透传 server.New 错误） |
| `cmd/lighty/` | CLI 参数解析、信号、固定输出契约、退出码；`yang validate` 直接调用 `yang.Registry` | `pkg/lighty`、`internal/yang`、stdlib | 业务逻辑 | **骨架已实现**（version 可用；其余依赖组件） |
| `bench/loadgen/` | 独立压测客户端（NETCONF/SSH 与 RESTCONF/HTTP，Go）；不 import `internal/*` | `x/crypto/ssh`、stdlib | 服务端逻辑 | stub（flag 契约已定） |
| `bench/harness.py`、`scripts/bench.sh` | 基准编排：构建、6 项指标、中位数、`METRIC` 输出 | Python 3 标准库 / bash | — | **已实现**；已用 dummy 自测；真实运行待组件 |
| `models/` | `models.go`（`go:embed std examples`）；`std/` 标准模型；`examples/` 示例模型；`manifest.json`（M4） | — | — | embed 就位；YANG 文本待 M4 |
| `e2e/` | 黑盒端到端测试（真实 `bin/lighty serve` + 真实 SSH/HTTP 客户端），覆盖 protocol-scope §5 | 仅测试依赖 | — | 目录与计划 README；实现待集成 |
| `examples/` | SDK 示例、样例数据 | — | — | 占位 README |
| `docs/research/` | 上游调研（只读输入） | — | — | 已完成（前人） |

### 2.3 计划中的装配顺序（`internal/server`，写进契约）

1. `yang.Registry.Load(cfg.Models...)`：加载内嵌标准模型 + `cfg.Models` 目录（递归 `*.yang`；同名同修订覆盖内嵌同模块）→ 编译出不可变 `*model.Schema`。
2. `codec.New(schema)`、事件总线（实现 `api.Notifier`）、静态 `Authenticator`（`cfg.Username`/`cfg.Password`，常量时间比较；空用户名/密码时不启用认证）。
3. `datastore.New(schema, events)`。
4. 解析 `cfg.HostKeyPath`（PEM → `ssh.ParsePrivateKey`）；空则生成临时 Ed25519 主机密钥。
5. `netconf.New(netconf.Config{Addr, Username, Password, HostKey}, services)` 与 `restconf.New(restconf.Config{Addr, BasePath:"/restconf"}, services)`。
6. `Start`：先 `netconf.Start`（同步绑定监听），再 `restconf.Start`（同步绑定监听）；任一失败则关闭已启动者并返回错误；两者都返回后 `Runtime.Start` 返回（`cmd/lighty` 此后打印 `LIGHTY READY`）。
7. `Close`：逆序（先 restconf 停止接收/排空，再 netconf 关闭所有会话并释放锁，再关闭事件总线），5 秒超时，幂等。

### 2.4 本轮 stub 的边界

- stub 只保证**编译**与**签名/枚举正确**：`yang.Load`、`datastore` 所有方法、`codec` 所有方法、`netconf.Start`、`restconf.Start`、`server.New` 返回 `ErrNotImplemented`；`netconf.Close`/`restconf.Close`/`ReleaseSession` 为安全空操作。
- `cmd/lighty version` 已按契约工作；`serve` 与 `yang validate` 当前分别以退出码 1 打印 not implemented 错误（如实失败，不伪造服务/指标）。
- `bench/harness.py` 已实现完整度量逻辑，用 dummy 二进制自测通过（见 §10.6）；对当前 stub 运行 `bash scripts/bench.sh` 会在 warm-up 阶段失败、stdout 无 `METRIC`、退出码 1。

---

## 3. 并发与内存模型

### 3.1 Schema

- 编译完成后 `*model.Schema` 及所有 `SchemaNode`/`Type` 被视为**不可变**；所有包只读。`yang.Registry.Load` 不得在运行期被并发调用；`Registry` 在 `server.New` 阶段加载完即冻结。
- `SchemaNode.ChildIndex` 是每个节点的 O(1) 数据子节点索引（穿透 choice/case），协议路由/编解码/校验均直接查表，不做反射或遍历搜索（`Children` 仅用于按声明顺序编码与 choice 互斥校验）。

### 3.2 Datastore（核心）

- 每个 datastore 持有**不可变数据树快照**（`*model.Tree`），通过 `atomic.Pointer[model.Tree]` 发布；读取 `Snapshot(ds)` 仅做一次原子 Load，**无锁、零拷贝、返回的树调用方只读**（允许永久持有；后续写入不会修改它）。
- 写入（`Edit/Replace/Clear/CopyConfig/Commit/DiscardChanges/Lock/Unlock`）由引擎级 `sync.Mutex` 串行化（MVP 一把写锁覆盖三个 datastore，简单且足够；若基准显示需要再按 datastore 拆分，接口不变）。
- 写事务采用**路径复制（copy-on-write）**：在快照基础上只复制被修改路径上的容器/列表/条目，未触及子树共享；应用完 `[]model.Edit` 后对结果整树做校验，全部通过才一次性原子发布新快照并递增 version。任何一步失败则丢弃新树，**datastore 完全不变**（天然原子回滚，无需 undo log）。`TestOnly` 只做校验/锁检查，不发布。
- 锁表 `map[model.Datastore]model.SessionID` 位于同一写锁内；读路径不检查锁。锁只在内存，进程重启清空。
- 成功发布后（非 `TestOnly`）在锁外/发布后向 `api.Notifier` 发布 `model.EventDataChange`（P1 语义；MVP 可先不发布，接口预留）；发布绝不阻塞写事务。
- 快照读取不需要 schema 校验（写入时已校验）；`Snapshot` 返回的树可能共享给多个 goroutine 只读，任何层不得 `Node.Clone` 后写回 datastore 之外修改共享节点。
- 内存：每 datastore 一棵树；写操作临时分配路径副本，旧快照被 GC 回收（读者持有期间保留）。空 datastore 仅一个虚拟根容器。

### 3.3 NETCONF 服务端

- 每个 SSH 连接：握手完成（密码认证）→ 分配唯一递增 `session-id`（十进制文本，如 `"1"`）→ 立即发送 server hello → 等 client hello（默认超时 10s，超时关连接）→ 进入会话循环。
- 会话内：读 goroutine 负责分帧/XML 解析（消息大小上限默认 8 MiB，超限回 `too-big` 并关闭或丢弃，实现时统一）；**同一会话请求串行处理**（严格按接收顺序，回复按序；MVP 每会话 window=1，多会话并发）。写端串行化（互斥/单 writer 通道），保证 `rpc-reply`/`notification` 不交错字节。
- 会话表 `map[uint32]*session` 由 `RWMutex` 保护；`kill-session` 通过取消 context + 关闭连接终止目标会话（目标不写回复，发起方收到 `<ok/>`）。
- `close-session`：停止接受新请求，等待在途请求完成，释放属于该会话的所有锁（`ReleaseSession`，委托给 `api.DataStore`）、关闭订阅、回 `<ok/>` 后关闭 SSH；连接异常断开同样必须 `ReleaseSession`。
- 会话并发上限默认 256，超出直接关闭新连接；每连接读写 deadline（默认读 5min 空闲超时？可配置；MVP 常量在 netconf 包内集中定义）。
- NETCONF 层不做重计算；编码/解码调用 `api.Codec`，数据操作调用 `api.DataStore`，均为并发安全。

### 3.4 RESTCONF 服务端

- 基于 `net/http`：`ReadHeaderTimeout=5s`、`ReadTimeout=30s`、`WriteTimeout=30s`（SSE P1 路径单独设置无 WriteTimeout）、`IdleTimeout=60s`、请求体上限 8 MiB（超限 413/`too-big`）。HTTP/1.1 keep-alive 为默认；MVP 不启用 TLS。
- 每个请求独立 goroutine；handler 无共享可变状态（只依赖 `api.Services` 与不可变 schema）；`Snapshot` 只读。
- 请求超时/context 传递到 `DataStore` 方法。
- 错误响应编码与 `Accept` 一致；`EncodeErrors` 由 `api.Codec` 提供。
- RESTCONF 写操作使用固定 `model.SessionID("restconf")`（与 NETCONF 数值 session-id 不冲突），因此会遵守他人持有的 datastore 锁（返回 409 `lock-denied`），但自身不持有锁。

### 3.5 Codec / 事件总线 / 认证

- `codec.Codec` 只持有不可变 `*model.Schema`，方法无共享可变状态，可并发调用；内部可对缓冲区/解码器使用 `sync.Pool`（不得池化 schema/node）。
- 事件总线（`internal/server` 实现 `api.Notifier`）：`RWMutex` 保护订阅集合；`Publish` 遍历订阅者对每个订阅执行非阻塞 `select { case ch <- ev: default: /* drop */ }`，**永不阻塞发布者**；每订阅缓冲默认 256（`Subscribe(<=0)`）；`Close` 幂等并关闭通道（`sync.Once`）。事件中的 `Node`/`Tree` 视为只读快照。
- 静态 `Authenticator`：常量时间比较用户名与密码（`crypto/subtle`）；`Services.Auth == nil` 表示禁用认证（NETCONF 接受任意密码，RESTCONF 不校验）；CLI/SDK 默认总是配置 `admin/admin`。

### 3.6 内存预算与性能约束

| 项 | 预算/估算 | 说明 |
|---|---|---|
| Go 运行时 + 空进程 | ~3–5 MB RSS | Go 1.25 静态二进制基线 |
| schema（标准 P0 + example） | ~1–3 MB | 紧凑结构体 + `ChildIndex` map；无 AST 保留在运行时（AST 在编译后可丢弃；`Module.Source` 保留 YANG 文本用于 `get-schema`） |
| 每 1000 条 list entry（约 5 leaf/entry） | ~0.4–0.8 MB | `Node` ~120 B + 小 map；COW 只在写时复制 |
| 空 datastore ×3 | < 200 KB | 三个虚拟根 |
| 每 NETCONF SSH 会话 | ~30–80 KB | SSH 加密状态 + 缓冲 + goroutine 栈 |
| HTTP 并发连接 | 每连接 ~10–20 KB | keep-alive、goroutine 栈 |
| 空闲常驻目标 | **~8–18 MB**（< 30 MB） | 基准实测 `rss_mb` 为准 |

热路径规则（所有模块必须遵守）：
- GET / `get-config` / RESTCONF GET：**不做校验、不复制整树、不反射**；从快照直接流式编码到复用的 `bytes.Buffer`/`[]byte`；列表查找用 `ChildIndex`/key 匹配，禁止 `fmt.Sprintf`、`reflect`、`encoding/json` 反射编码（JSON 编码器手写，`encoding/json` 仅可用于测试/非热路径）。
- 每请求日志默认关闭（error 除外）；`slog` 默认在 stderr。
- 预编译正则（`pattern` 编译一次存 `Pattern.Expr`）；预计算命名空间/前缀/能力 URI 字符串；`strconv.AppendXxx` 替代 `Sprintf`。
- 减少分配：编码缓冲 `sync.Pool`；XML 解码复用 `xml.Decoder` 不可跨请求（或手写 tokenizer）；帧读取用可复用读缓冲（限制最大消息）。
- NETCONF SSH 加密是吞吐瓶颈：靠多会话并发扩展；不得在会话内串行化之外再加全局锁（datastore 读无锁）。
- 发布构建可用 `-ldflags="-s -w"` 进一步压缩，但基准契约度量的是默认 `go build` 产物。

---

## 4. 冻结契约：`internal/model`

> 代码位置：`internal/model/*.go`；测试：`internal/model/model_test.go`。以下为语义补充；字段/方法签名以代码为准。

### 4.1 基础

- `QName{Module, Name string}`：`Module` 为 **YANG module 名**（不是 prefix，也不是 namespace）；`String()` 为 `module:name`（`Module==""` 时仅 `name`）；`ParseQName` 解析同格式（空 module 允许；不接受多个 `:` 或空段）。**choice/case 名、grouping 名永远不作为数据 QName/PathStep 出现。**
- `Datastore`：`running`/`candidate`/`startup`（`Valid()`）。
- `SessionID`：`""` 为 `SystemSession`（绕过锁检查、不可加锁）；NETCONF 会话用十进制文本 `"1"`、`"2"`…；RESTCONF 用 `"restconf"`。
- `Encoding`：`"xml"` / `"json"`。
- `ContentFilter`：`ContentAll`（默认零值）/`ContentConfig`/`ContentNonConfig`。
- `Value{Kind ValueKind, Str string}`：可比较（`==` 即规范化相等）。`Str` 为**规范词法形式**：
  - `KindString`：原字符串；`KindInt`：十进制、无多余前导零（`0` 为 `"0"`）；`KindUint`：同上无符号；`KindDecimal`：恰好 `fraction-digits` 位小数（如 `"12.50"`）；`KindBool`：`"true"`/`"false"`；`KindEmpty`：`""`；`KindBinary`：标准 base64（带填充）；`KindBits`：按位位置升序、单空格分隔的 bit 名；`KindEnum`：枚举名；`KindIdentityRef`：`module:identity`（定义模块名，非 prefix）；`KindInstanceID`：module 名限定路径；`KindLeafRef`：目标类型的规范词法；`KindAny`：任意文本。
  - `Kind` 同时记录 JSON 表示类别：`IsNumber()` 为 true 的（int/uint/decimal）编为 JSON number；bool 编为 JSON bool；`KindEmpty` 编为 `[null]`；其余为 JSON string。union 在解码时选定成员，`Kind` 记录所选成员类别，保证 JSON 往返类型正确。
  - 构造器：`StringValue/IntValue/UintValue/DecimalValue/BoolValue/EmptyValue/BinaryValue/BitsValue/EnumValue/IdentityRefValue/InstanceIDValue/LeafRefValue/AnyValue`；访问器 `Int64()/Uint64()/Bool()` 带 Kind 检查。
  - 实现方必须在写入/存储前规范化（如 int `"01"` → `"1"`、decimal 补齐小数位、bool/empty 类型化）；规范化由 codec/datastore 校验完成。
- `Path []PathStep`，`PathStep{QName, Keys []KeyValue, Value *Value}`：`Keys` 为 list 条目的完整键（按 schema key 声明顺序）或为空（表示整个 list）；`Value` 仅用于寻址单个 leaf-list 值（`Keys` 为空）。`Path.String()` 为调试/错误路径格式 `/mod:node[k='v']/mod:leaf`（leaf-list 为 `[.='v']`）；`Clone/Equal/IsZero`。顶层路径首步必须带模块名。**错误路径最终上线格式由协议层按各自规则渲染**（NETCONF 通常不加前缀或按需加 prefix；RESTCONF 用模块名）。

### 4.2 Schema

- `SchemaKind`：`SchemaContainer/List/Leaf/LeafList/AnyData/AnyXML`（`IsData()` 为真）以及 `SchemaChoice/Case/RPC/Action/Notification/Input/Output`。
- `SchemaNode` 关键字段：
  - `QName`、`Kind`、`Config`（有效 `config true/false`；编译器必须显式设置）、`Mandatory`、`Presence`、`Default`、`Units`、`Type`（leaf/leaf-list）、`Keys`（list key 顺序）、`Description`、`When`、`Must`、`Unique`、`MinElements`、`MaxElements`（0=无上限）。
  - `Children []*SchemaNode`：**声明顺序的 schema 子节点**，含 `SchemaChoice`（其 `Children` 为各 `SchemaCase`）与 `SchemaCase`（其 `Children` 为数据节点）；RPC/Action 的 `Children` 包含 `SchemaInput`/`SchemaOutput`；Notification 的 `Children` 为负载数据节点；容器/列表的 `Children` 可含嵌套 `SchemaChoice` 与（P1）嵌套 notification/action（后者分别放 `Actions`/`Notifications`）。
  - `ChildIndex map[QName]*SchemaNode`：**直接数据子节点的 O(1) 索引，穿透 choice/case**（`case` 内节点以其自身 QName 为 key；同一容器内若两个 case 含相同 QName，编译器必须报错——歧义）。`RPC`/`Action` 的 `ChildIndex` 等同其 `Input` 的参数索引（便于 NETCONF 以 rpc 元素根直接解码 input）；`Input`/`Output` 各自的 `ChildIndex` 为参数索引；`Notification` 的 `ChildIndex` 为负载子节点。`Choice` 的 `ChildIndex` 不要求填充（用 `Children` 遍历 cases）。
  - `Actions []*SchemaNode`（container/list 上 YANG 1.1 action，P1）与 `Notifications []*SchemaNode`（嵌套通知，P1）；`Action(q)`/`Notification(q)` 线性查找。
  - `Child(q)`（查 `ChildIndex`）、`Input()`/`Output()`（在 `Children` 中按 Kind 找）。
  - `Parent` 指 schema 父节点（augment 节点的 Parent 是目标父节点，QName.Module 是 augment 模块）。
  - `SchemaInput`/`SchemaOutput` 为合成节点：`QName = {Module: <rpc/action 所属模块>, Name: "input"/"output"}`，`Parent` 为该 RPC/Action，`Children` 为参数；无 input/output 语句时可省略或建成空节点（实现需一致；`RPC.ChildIndex` 仍对应 input 参数）。
- `Type`：`Kind`（19 种内置/组合类型见代码）、`Ranges`、`Lengths`、`Patterns`（`Expr` 为已编译到 Go RE2 且按 YANG 规则锚定的表达式）、`FractionDigits`、`Enums`、`Bits`、`Union []*Type`、`IdentityBases []QName`、`LeafRefPath`（**已把 prefix 解析为 module 名**的路径，如 `/exsys:system/exsys:interface/exsys:name`）、`RequireInstance`（默认 true；`HasRequireInstance` 记录 1.1 是否显式出现）。`Default`/`Units` 解析到 `SchemaNode`。
- `Module{Name, Revision, Namespace, Prefix, YangVersion, Imports, Includes, Features, Deviations, Source, Origin, SHA256}`。`YangVersion` 规范化为 `"1.0"`（缺省或 `yang-version 1`）或 `"1.1"`。`Features` = 已启用 feature 名（P1；MVP 默认全启用并列出）；`Deviations` = 作用于本模块的 deviation 模块名（P1）。`Source` 为原始 YANG 文本（`get-schema` 用）；`SHA256` 为 `Source` 的十六进制摘要；`Origin` 如 `embedded:std/ietf-yang-library@2019-01-04.yang` 或绝对路径。
- `Schema`：`Modules`（按 Name 排序）、`ModuleIndex`（by Name；每个模块名仅保留一个修订）、`Data`/`DataIndex`（顶层数据节点，全部模块）、`RPCs`/`RPCIndex`（顶层 rpc/action）、`Notifications`/`NotificationIndex`（顶层通知）、`Identities`/`IdentityIndex`、`ModuleSetID`。
  - 方法：`Module(name)`、`RootData(q)`、`Identity(q)`、`RPC(q)`、`Notification(q)`、`DerivesFrom(q, base)`（`q==base` 或沿 `Bases` 传递派生；未知 identity 为 false）。
  - **ModuleSetID 公式**（`lighty-go/v1`）：对所有 `Modules` 按 `Name` 升序，拼接 UTF-8 行 `"lighty-go/v1 " + Name + "@" + Revision + "\n"`，取 SHA-256 小写十六进制（64 字符）。P1 加入 feature/deviation 时升级版本前缀。
- `Identity{QName, Bases []QName, Description}`；`MustExpr{Expr, ErrorMessage, ErrorAppTag}`；`Range{Min, Max string}`（规范化边界字符串）；`Pattern{Expr, Inverted}`；`Enum{Name, Value}`；`Bit{Name, Position}`。

### 4.3 数据树、Edit、事件

- `NodeKind`：`NodeContainer`、`NodeList`（条目在 `Entries`）、`NodeListEntry`（条目为命名子节点，key leaf 在 `Children` 中）、`NodeLeaf`（`Value`）、`NodeLeafList`（`Values` 有序）、`NodeAnyData`/`NodeAnyXML`（`Raw` + `RawFormat`）。
- `Node` 字段：`Kind`、`QName`、`Def *SchemaNode`、`Op EditOp`、`Value`、`Values`、`Children map[QName]*Node`、`Entries []*Node`、`Raw []byte`、`RawFormat Encoding`。
  - 约定：`Def` 指向 schema 节点（codec/datastore 产生的节点必设；仅测试可手建 nil Def 的树）。`Node.Op` 仅在传给 `DataStore.Edit` 的**载荷**上有效；**存储/快照中的节点 `Op` 一律为 `OpNone`**。`Node.QName` 与 `Def.QName` 一致（虚拟根 `Tree.Root` 例外：`QName{}`、`Def==nil`、`Kind==NodeContainer`）。
  - 方法：`Child(q)`、`Entry(keys []KeyValue)`（按全部 key 匹配条目，顺序查找，key 缺失/值不等不匹配；`keys` 为空返回 nil）、`Clone()`（深拷贝含 Def 指针/Op/Raw）。
  - 构造器：`NewContainer(q)`、`NewList(q)`、`NewListEntry(q)`、`NewLeaf(q, v)`、`NewLeafList(q, vals...)`、`NewAnyData(q, raw, enc)`、`NewAnyXML(q, raw, enc)`。构造函数不设 `Def`（调用方设）。
- `Tree{Root *Node}`；`NewTree()` 创建空虚拟根；`Clone()`；`Lookup(p Path) *Node`：对 list 步带 `Keys` 返回匹配条目，不带 `Keys` 返回 list 节点（只能作为末步继续）；leaf-list 带 `Value` 返回 leaf-list 节点本身；不存在返回 nil。**choice/case 不出现在路径中。**
- `Edit{Path Path, Op EditOp, Node *Node}`：语义见 §6.2。`EditOp`：`OpNone`（继承/存储态；作为 Edit 根操作等价 `OpMerge`）、`OpMerge`、`OpReplace`、`OpCreate`、`OpDelete`、`OpRemove`（P1）。
- `Event{Kind, Time, Datastore, Op ChangeOp, Path, Old, New, QName, Data, Session}`（`EventDataChange`/`EventNotification`/`EventSession`；`ChangeCreated/Modified/Deleted`）。P1 使用；`EventNotification.Data` 为容器节点（`Def`=SchemaNotification，`Children`=负载）；`EventDataChange` 的 `New`/`Old` 为受影响子树只读快照。
- `Error`：见 §8。

---

## 5. 冻结契约：`internal/api`

> 代码位置：`internal/api/*.go`。签名以代码为准，以下补充语义。

### 5.1 `SchemaProvider` / `Authenticator` / `RPCService` / `Services`

```go
type SchemaProvider interface { Schema() *model.Schema }
type Authenticator interface { Authenticate(username, password string) bool }
type RPCService interface {
    InvokeRPC(ctx context.Context, q model.QName, input *model.Node) (*model.Node, error)
    InvokeAction(ctx context.Context, target model.Path, q model.QName, input *model.Node) (*model.Node, error)
}
type Services struct {
    Schema *model.Schema
    Store  DataStore
    Codec  Codec
    Events Notifier      // optional
    RPC    RPCService    // optional
    Auth   Authenticator // nil => auth disabled
    Logger *slog.Logger  // nil => slog.Default()
}
func (s Services) Log() *slog.Logger
```

- `RPCService.InvokeRPC`：`input` 为容器节点，`Def` 为 `SchemaInput`（无参数时可为 nil 或 `Def` 为 RPC 节点）；返回 `output` 容器节点（`Def` 为 `SchemaOutput`；无输出返回 nil）；错误为 `*model.Error`。`InvokeAction` 的 `target` 为 action 所在数据节点路径。
- `Services` 由 `internal/server` 装配后传入各协议服务器；`Schema/Store/Codec` 非 nil。P1 能力（`Events`/`RPC`）为 nil 时协议层须返回 `operation-not-supported`。

### 5.2 `DataStore`

```go
type EditOptions struct { TestOnly bool }

type DataStore interface {
    Snapshot(ds model.Datastore) (*model.Tree, error)
    Edit(ctx context.Context, session model.SessionID, ds model.Datastore, edits []model.Edit, opts EditOptions) error
    Replace(ctx context.Context, session model.SessionID, ds model.Datastore, tree *model.Tree) error
    Clear(ctx context.Context, session model.SessionID, ds model.Datastore) error
    CopyConfig(ctx context.Context, session model.SessionID, src, dst model.Datastore) error
    Commit(ctx context.Context, session model.SessionID) error
    DiscardChanges(ctx context.Context, session model.SessionID) error
    Validate(ctx context.Context, ds model.Datastore) error
    Lock(session model.SessionID, ds model.Datastore) error
    Unlock(session model.SessionID, ds model.Datastore) error
    ReleaseSession(session model.SessionID)
}
```

- 所有方法并发安全；失败返回 `*model.Error`（或可被 `model.AsError` 识别的包装）。
- `Snapshot` 返回不可变快照（调用方不得修改）；`running/candidate/startup` 始终存在。
- 写操作要么全部成功，要么完全不生效（含不发布事件）；`opts.TestOnly` 仅用于 `Edit`。
- 锁规则与各操作语义见 §6。

### 5.3 `Codec`

```go
type DecodeOptions struct { Wrapper bool }
type EncodeOptions struct {
    Pretty       bool
    NoWrapper    bool
    Content      model.ContentFilter
    WithDefaults string // ""(显式) | explicit | trim | report-all | report-all-tagged (P1)
}
type Codec interface {
    DecodeTree(data []byte, enc model.Encoding, opts DecodeOptions) (*model.Tree, error)
    EncodeTree(tree *model.Tree, enc model.Encoding, opts EncodeOptions) ([]byte, error)
    DecodeNode(data []byte, enc model.Encoding, def *model.SchemaNode, opts DecodeOptions) (*model.Node, error)
    EncodeNode(node *model.Node, enc model.Encoding, opts EncodeOptions) ([]byte, error)
    EncodeErrors(errs []*model.Error, enc model.Encoding) ([]byte, error)
}
```

用法约定（协议工程师必须按此调用，避免重复造轮子）：
- NETCONF 请求：`<config>`/`<data>` 内层文档用 `DecodeTree(data, XML, DecodeOptions{Wrapper:true})`；`<rpc>` 中 YANG RPC 输入用 `DecodeNode(操作元素字节, XML, rpcSchemaNode, ...)`；RESTCONF RPC 输入用 `DecodeNode(body, enc, rpcSchemaNode.Input(), ...)`（body 根为 `<input>`/`"module:input"`）。
- NETCONF 回复：`<data>` 内容用 `EncodeTree(snapshotOrFilteredTree, XML, opts)` 后包 `<data>`；RPC output 用 `EncodeNode(outputNode, XML/JSON, EncodeOptions{NoWrapper:true})` 取裸参数子元素（NETCONF），RESTCONF 用默认 `NoWrapper:false` 生成 `<output>`/`"module:output"`。
- RESTCONF GET 单资源用 `EncodeNode(node, enc, opts)`；`/restconf/data` 根用 `EncodeTree`；写请求体用 `DecodeTree`（顶层单节点）或 `DecodeNode(def)`（嵌套目标已知 schema 节点时）。
- 通知（P1）：`EncodeNode(notifNode, enc, opts)`（`Def.Kind==SchemaNotification`，根为通知元素）；RESTCONF SSE 外壳由 restconf 拼接。
- `EncodeErrors` 仅生成 RFC 8040 `ietf-restconf:errors` 文档；NETCONF 的 `<rpc-reply><rpc-error>` 由 netconf 自行拼装（可复用 model.Error 字段映射，见 §8）。
- 任何编码/解码错误必须是 `*model.Error`（语法错误 `malformed-message`，未知节点/值错误见 §8）。

### 5.4 `Notifier` / `Subscription`

```go
type Subscription interface {
    Events() <-chan model.Event
    Close()
}
type Notifier interface {
    Publish(ev model.Event)
    Subscribe(buf int) Subscription
}
```

`Publish` 非阻塞、慢消费者丢弃事件；缓冲默认 256；`Close` 幂等并关闭 channel。`internal/server` 实现（P1 使用）。数据变更事件由 datastore 在成功写入后发布（P1 语义细化在 P1 迭代补充，不改变接口）。

---

## 6. Datastore 语义（契约）

### 6.1 三个 datastore 与生命周期

| 项 | running | candidate | startup |
|---|---|---|---|
| 初始内容 | 空树 | 空树（= running 的副本） | 空树 |
| 可写 | 是（`writable-running`） | 是 | 是 |
| `Edit/Replace` | 允许 | 允许 | 允许 |
| `Clear`（delete-config） | **拒绝** `operation-not-supported` | 重置为当前 running 内容 | 清空为空树 |
| `CopyConfig` 作为源 | 允许 | 允许 | 允许 |
| `CopyConfig` 作为目标 | 允许（原子替换） | 允许（原子替换） | 允许（原子替换） |
| `Commit` | 目标 | 源 | 无关 |
| `DiscardChanges` | 无关 | 重置为当前 running 内容 | 无关 |
| `Validate` | 允许 | 允许 | 允许 |
| 锁 | 允许 | 允许 | 允许 |

- `Commit`：取 candidate 快照 → 完整校验（同 §6.5）→ 锁检查（running 与 candidate 均不得被其他会话锁定）→ 原子发布为 running。成功后 candidate 内容与 running 相同（共享同一快照也可）；此后直接编辑 running **不会**自动同步到 candidate（再次 `DiscardChanges` 才同步）。失败时两方面均不变。
- 所有 datastore 仅内存；进程重启为空；无磁盘快照/日志。无初始数据导入功能（`startup` 不被自动加载到 running；如需可由运维 `copy-config startup -> running`）。
- 无 operational datastore；`Snapshot` 只返回配置数据。`get` 与 `get-config` 的差异在 MVP 中仅体现为数据源/语义（均返回 config 数据）。

### 6.2 `Edit` 应用语义（`DataStore.Edit` 的确定性算法）

输入 `edits []model.Edit` 在**同一工作树**上按顺序应用；全部成功后整树校验；任一步失败则放弃全部。每一步：

1. **目标解析**：`edit.Path` 非空；逐 step 按 schema 解析（root 从 `Schema.DataIndex` 开始，list 步按 `Keys` 匹配/定位条目，`ChildIndex` 穿透 choice/case）。未知 QName → `unknown-element`；若 `QName.Module` 非空且该位置存在同名但不同模块的节点 → `unknown-namespace`；step 指向 list 但 `Keys` 数量/顺序与 `schema.Keys` 不符 → `missing-element`/`invalid-value`；step 指向 leaf-list 且 `Value` 为 nil 视作整个 leaf-list。缺失中间容器/列表（非 delete/remove）按需创建（merge/create/replace 均如此；create 需保证整条路径不存在？**定义**：只有最终目标要求不存在；祖先容器可自动创建）。路径穿越 `config false` 节点做写操作 → `access-denied`。
2. **载荷检查**：若 `Node != nil`，`Node.QName` 必须等于末 step 的 QName（否则 `bad-element`）；`Node.Kind` 必须与 schema 节点类型一致（容器↔NodeContainer，list↔NodeList 或 NodeListEntry（当目标为条目），leaf↔NodeLeaf，leaf-list↔NodeLeafList，any↔NodeAnyData/AnyXML；不符 `bad-element`）。载荷递归结构校验同规则；每个节点的 schema 必须存在且 `Config==true`（否则 `unknown-element`/`access-denied`）；节点 key 必须存在（见下）。
3. **有效操作**：递归解析每个载荷节点的有效 op：`node.Op != OpNone` 用自身，否则继承父节点有效 op；根载荷继承 `edit.Op`，`edit.Op == OpNone` 视为 `OpMerge`。`edit.Op` 为 `OpDelete`/`OpRemove` 时按"删除目标节点/条目/leaf-list 值"处理（`Node` 必须为 nil 或忽略其内容）。合法组合：根 op ∈ {merge, replace, create, delete, remove}；继承到子节点的 op 同理。
4. **应用**（对工作树路径复制后的副本）：
   - **merge**：
     - container：目标不存在则创建；对每个载荷子节点递归 merge；未提及的子节点保留。
     - list（载荷为 NodeList 且路径指向 list 集合）：按 key 匹配现有条目；存在则递归 merge 该条目，不存在则新增条目；载荷重复 key → `data-exists`；载荷条目缺 key → `missing-element`。
     - list entry（路径带 keys 或载荷为 NodeListEntry）：先按路径 keys/载荷 key 确认条目；存在则递归 merge；不存在则创建条目（key 从载荷或路径补齐，冲突 `invalid-value`）。
     - leaf：设值（覆盖）。
     - leaf-list：把载荷 `Values` 中尚不存在的值按顺序**追加**到现有值之后（RFC 6241 merge；值相等按规范词法比较）；重复值只保留一次。
     - anydata/anyxml：整体替换 `Raw`/`RawFormat`。
   - **replace**：目标整棵子树替换为载荷（容器/list 条目/leaf-list 的全部值；未在载荷出现的子节点被删除）；目标不存在则创建；对于 list 集合：整个列表替换为载荷条目（`Node.Entries`）；路径指向 list 条目时只替换该条目（其余条目保留）；载荷 key 必须与路径 keys 一致（冲突 `invalid-value`）。
   - **create**：最终目标必须**不存在**（否则 `data-exists`）；创建载荷整棵子树（祖先可自动创建）；list 集合的每个载荷条目按 key 检查（任一已存在 → `data-exists`）；leaf-list 的每个值若已存在 → `data-exists`；缺 key → `missing-element`。
   - **delete**：最终目标必须存在（否则 `data-missing`）；删除容器/叶子/list 集合（所有条目）/指定 key 条目/leaf-list 指定值（`PathStep.Value`）或整个 leaf-list；删除叶子/条目不存在 → `data-missing`。
   - **remove**（P1）：同 delete，但目标不存在时静默成功。
   - 列表 key：路径已用 `Keys` 定位条目时，载荷缺 key leaf 则从路径填入；载荷中 key 值与路径不一致 → `invalid-value`（错误路径指向 key leaf）。
   - `config false` 节点的任何写操作（含 merge 创建）→ `access-denied`。
   - `default` 不写入存储；默认值只在编码阶段按 `with-defaults` 处理（P1）。
5. **整树校验**（§6.5）通过后发布；`opts.TestOnly` 为 true 时到此返回 nil 而不发布（也不发事件）。

原子性：多 `Edit` 要么全部生效要么一个都不生效；单条 edit 内部同。

### 6.3 锁

- `Lock(session, ds)`：`session == ""` → `invalid-value`；若 ds 已被其他 session 锁定 → `lock-denied`（`Error.Info[model.InfoSessionID]` = 持有者 session 文本）；已被本 session 锁定 → 幂等成功；否则记录 owner 并成功。
- `Unlock(session, ds)`：非持有者或未锁 → `operation-not-supported`（NETCONF 规范映射）；持有者释放成功。`ReleaseSession(session)` 释放该会话持有的所有锁；`session==""` 为 no-op。
- 锁检查矩阵（非 `SystemSession` 的调用者）：

| 操作 | 需要检查的锁 |
|---|---|
| `Edit/Replace/Clear`（目标 ds） | 目标 ds |
| `CopyConfig(src,dst)` | 仅 dst（src 只读不受锁影响） |
| `Commit` | running **和** candidate（避免发布他人正在编辑的 candidate，及覆盖他人锁定的 running） |
| `DiscardChanges` | candidate |
| `Lock` | 见上（冲突 → lock-denied） |
| `Validate/Snapshot` | 不检查（读不受锁阻塞） |
| `Unlock` | 所有权检查（非锁冲突） |

- `SystemSession` 绕过所有锁检查且不能加锁（内部/运维操作）。
- RESTCONF 写使用 `SessionID("restconf")`：会被 NETCONF 会话持有的锁阻止（`lock-denied` → HTTP 409），但不持有锁；两个并发 RESTCONF 写属于同一 session 不互相冲突（由写锁串行化）。
- NETCONF `close-session`/连接断开/`kill-session` 必须调用 `ReleaseSession`；RESTCONF 不调用。

### 6.4 `CopyConfig` / `Replace` / `Clear`

- `Replace(ds, tree)`：先整树校验（含 schema 结构/类型/约束；`Node.Op` 必须忽略/清零，`Def` 可由 datastore 依据 schema 重绑或要求调用方由 codec 生成）；失败不变；成功后发布。`Node.Op` 在存储态强制 `OpNone`。
- `CopyConfig(src,dst)`：`src==dst` 为 no-op 成功；读取 src 快照，校验，检查 dst 锁，替换 dst；源树不可被修改（共享/克隆均可）。
- `Clear(ds)`：running → `operation-not-supported`；candidate → 发布 running 当前快照（等同 discard）；startup → 发布空树；检查目标锁；发布事件（若启用）。

### 6.5 校验（`DataStore.Validate` 与写后校验共用）

MVP 必须校验（错误标签见 §8 表）：
1. 结构：每节点在 schema 中合法（未知 → `unknown-element`/`unknown-namespace`）；Kind 匹配；list 条目 key 完整（缺失 `missing-element`）、key 类型合法且条目间唯一（重复 `data-exists`）；`Node.Op == OpNone`。
2. 值类型与约束：内置类型词法/边界/符号/小数精度（拒绝多余小数位或小数位不足按类型规范）、`range`/`length`/`pattern`（含 invert-match）/`enumeration`/`bits`（位置合法、不重复）/`binary` base64/`boolean`/`empty`/`decimal64`；`union` 至少成员匹配（按声明顺序）；`identityref` 必须是已知身份且 `Schema.DerivesFrom(value, base)` 对每个 base 成立；`leafref` 按规范化 `LeafRefPath` 求值，`require-instance` 为 true 时目标实例必须存在（支持相对/绝对路径、list key 谓词、`current()` 基础形式；跨模块以 module 名解析）；`instance-identifier` 语法与目标 schema 节点合法。非法 → `invalid-value`（路径定位到该节点/key leaf）。
3. 节点存在性：`mandatory` 叶子/choice 必须存在，缺失 → `data-missing`；`presence` 容器语义（仅存在性影响，无默认填充）；list/leaf-list `min-elements` 不足 → `data-missing`，`max-elements` 超出 → `invalid-value`。
4. choice/case 互斥：同一 choice 下至多一个 case 有数据实例，冲突 → `invalid-value`（错误路径指向 choice 所属父节点/choice 路径），不论该节点是 merge 还是 replace 写入。
5. `unique`（P1 完整；MVP 对直接子 leaf 的 unique 元组实现）：重复 → `data-exists`。
6. `must`/`when`（**P1**）：MVP 不求值（不拒绝）；P1 按 XPath 子集求值，违反 → `operation-failed` + `error-app-tag`/`error-message`/`error-path`。
7. `config false`：存储树不得包含 `config false` 数据节点（写时已拒绝）。
8. 多约束错误：MVP 返回确定性第一个错误（遍历顺序：schema 声明顺序、key 顺序、值顺序）为 `*model.Error`；P1 可返回多个（协议层聚合）。

`Validate(ctx, ds)` 对当前快照执行 1–5（对已有树同样拒绝非法内容，例如通过 bug/测试注入）；不修改状态。

---

## 7. Codec 语义与 YANG 范围

### 7.1 编解码规则（MVP）

- **XML（RFC 7950）**：元素名=节点本地名；命名空间使用定义模块的 `namespace`；同一元素嵌套中模块变化时声明新 `xmlns`（允许在每元素上显式声明，保证正确优先于字节紧凑）；list 条目直接作为 `<list>` 的子元素（无 wrapper）；key 是条目普通子 leaf；choice/case 元素不出现；leaf-list 每个值一个元素；`empty` 为 `<leaf/>`；`identityref` 值 `prefix:identity`（prefix 由 codec 为模块选择并声明 `xmlns:prefix`；接受任意声明前缀）；`instance-identifier` 同样使用前缀并在每步带模块限定；anydata/anyxml 内容原样嵌入（受 `RawFormat` 限制，见 §13）；数字/布尔/decimal/bits/binary 按 YANG 规范词法。
- **JSON（RFC 7951）**：对象顶层成员必须用 `module:name` 限定；嵌套成员仅在与父模块不同（或顶层）时限定；list 为数组；list 条目为对象（key 作为字段）；leaf-list 为数组；`empty` 为 `[null]`；`identityref` 为 `"module:identity"`；`instance-identifier` 为 module 名限定字符串；anydata 为内嵌 JSON；数字用 JSON number（`int64`/`uint64` 边界按字符串精度处理，编码时先解析/规范化再输出）；boolean 为 JSON bool；字符串按 JSON 转义。
- **解码严格性**：顶层未限定/未知模块、未知元素、元素形态不符、类型非法均返回 `*model.Error`（`malformed-message`/`unknown-element`/`unknown-namespace`/`bad-element`/`invalid-value`）。JSON 未知字段拒绝；重复 JSON 字段拒绝；XML 注释/PI 忽略；DTD/外部实体不解析（防 XXE）。解码后所有 `Value` 规范化；所有 `Node` 带 `Def` 与 `Op`（仅载荷）。
- **信封/包装**：`DecodeTree` + `Wrapper=true`：XML 根元素是 `<config>`/`<data>` 等信封，子元素为顶层数据节点；`Wrapper=false`：XML 根元素是单个顶层数据节点（RESTCONF 资源体），JSON 始终是对象（成员为顶层节点）。`EncodeTree`：JSON 为一个对象；XML 为顶层元素序列（无 XML 声明、无信封；协议层自包 `<data>`/`<config>`）。`EncodeNode`：数据节点→根元素为其 QName；`Def.Kind==SchemaInput/SchemaOutput` → 根元素 `<input>`/`<output>`（JSON `"module:input"`/`"module:output"`），除非 `EncodeOptions.NoWrapper=true`（输出参数子元素序列/裸对象）；`SchemaNotification` → 根元素为通知 QName。`DecodeNode`：根元素/成员必须对应 `def`（RPC 输入可直接以 RPC 节点为 def，操作元素内为参数；RESTCONF 以 `Input` 为 def，根为 `<input>`/`"module:input"`）。
- **选项**：`Pretty` 缩进（JSON 2 空格、XML 2 空格）；`Content` 跳过 `config false`（`ContentConfig`）或仅 `config false`（`ContentNonConfig`）；`WithDefaults`：MVP 仅 `explicit`（不输出默认值）；其他值 P1，MVP 收到非空非 explicit 时返回 `operation-not-supported`。
- **错误文档**：`EncodeErrors`：JSON 为 `{"ietf-restconf:errors":{"error":[{...}]}}`；XML 为 `<errors xmlns="urn:ietf:params:xml:ns:yang:ietf-restconf"><error>...`；字段 `error-type`、`error-tag`、`error-app-tag`（若有）、`error-path`（若有）、`error-message`、`error-info`（每 key 一个子元素/成员，值字符串）。`errs` 为空返回空文档（`{"ietf-restconf:errors":{}}`/对应 XML）。
- **未支持格式**：未知 `Encoding` → `operation-not-supported`/`invalid-value`（协议层在分发前校验）。

### 7.2 YANG 编译范围

MVP（P0，必须）：
- `module`、`yang-version`（1.0/1.1，规范化 `"1.0"`/`"1.1"`；1.0 拒绝 1.1 专属语句——action/anydata/modifier/多 base/leaf-list default/choice default/notification 嵌套等）、`namespace`、`prefix`、`revision`（取该模块最新修订加载；每模块名只保留一个修订）、`import`（含 `revision-date` 精确解析；无 `revision-date` 选最新；缺失依赖/修订冲突/循环 import → 加载失败并报模块名与路径/行号）。
- `typedef`（作用域、类型链、限制收紧校验、继承 default/units、循环定义拒绝）；`grouping`/`uses`/`refine`（展开、嵌套 uses、refine 覆盖允许项、grouping 不成为数据节点）；`augment`（绝对 `/mod:node` 与相对路径；增补节点 QName.Module 为 augment 模块；目标不存在/类型不符在加载期报错；跨模块 augment 不依赖解析顺序）；`choice`/`case`（含 short-case，case 不出现在数据/路径/线格式；支持嵌套 choice）。
- 数据节点：`container`（presence）、`leaf`、`leaf-list`、`list`（`key`、`config false` 的 keyless list；`min/max-elements`/`unique` 元数据编译，完整执行 P1）、`anydata`/`anyxml`（解析与 schema；无 key；MVP 编码按 §7.1 有限支持）——anydata/anyxml 若影响进度可 P1，但 schema 编译必须接受。`rpc`（input/output）、顶层 `notification`；嵌套 `action`/嵌套 `notification` 为 P1。
- `identity`/`identityref`（模块内/跨模块 base、派生关系）；`leafref`（相对/绝对路径、list key 谓词、`current()` 基础形式；编译期把 prefix 规范化为 module 名；`require-instance` 默认 true；1.1 显式 false 为 P1）；`union`（嵌套 union/typedef/enum/identityref/leafref，按声明顺序匹配）；`instance-identifier`；所有内置类型与限制：`string`、`int8/16/32/64`、`uint8/16/32/64`、`decimal64`（fraction-digits）、`boolean`、`empty`、`binary`、`bits`、`enumeration`、`union`、`identityref`、`leafref`、`instance-identifier`；`range`/`length`/`pattern`（含 `modifier invert-match` 为 P1；MVP 解析并支持基本）、default/units。
- `config true/false` 继承；`mandatory`、`presence`；`deviation`（P1）、`feature`/`if-feature`（P1；MVP 接受并默认全部启用）、`when`/`must`（P1 求值；MVP 解析保存）、`ordered-by`/`unique`/`min/max-elements` 完整语义 P1。
- **未知 extension 容忍（P0）**：未知 extension 语句（带参数/子语句）必须成功解析并忽略，不得导致模型加载失败——这是加载 IETF/IANA 模型的前提。已知 extension 声明/保留 P1，annotation/元数据 P2。
- 子模块 `include`/`belongs-to`：P1（但 import 必须支持）；YIN：P2；schema mount：P2；完整 XPath：P2。
- 错误：加载/编译失败必须返回可定位错误（模块名、文件/行号或路径、原因），启动失败（CLI 退出 1，stderr）；不得静默忽略悬空 augment/leafref 路径（leafref 路径无法解析为 schema 路径时 P0 报错；运行时求值仅处理实例存在性）。
- 特性开关（P1）：默认启用模块声明的全部 feature 并写入 `Module.Features`（yang-library 展示）；P1 允许配置禁用并按 `if-feature` 表达式裁剪 schema。

### 7.3 模型集合

- 内嵌 `models/std` 与 `models/examples`（`models.Builtin`）；`Registry.Load(dirs...)` 加载内嵌 + 目录（递归 `*.yang`；同名同修订目录文件覆盖内嵌；存在多修订时选最新且记录 conflict/override 规则——MVP 每个模块名仅一个版本，同模块多修订加载失败并提示）。
- 标准集（P0/P1，revision 依据 `docs/research/protocol-scope.md` §4.2）：`ietf-yang-types@2013-07-15`、`ietf-inet-types@2013-07-15`、`ietf-interfaces@2018-02-20`、`iana-if-type@2023-01-26`、`ietf-netconf@2011-06-01`、`ietf-netconf-monitoring@2010-10-04`、`ietf-yang-library@2019-01-04`、`ietf-restconf@2017-01-26`；P1 集：`ietf-ip@2018-02-22`、`ietf-restconf-monitoring@2017-01-26`、`ietf-yang-patch@2017-02-22`、`ietf-yang-metadata@2016-08-05`、`ietf-netconf-with-defaults@2011-06-01`、`ietf-netconf-nmda@2019-01-07`、`ietf-datastores@2018-02-14`、`ietf-origin@2018-02-14`、`notifications@2008-07-14`、`ietf-netconf-notifications@2012-02-06`、`ietf-subscribed-notifications@2019-09-09`（P2）。
- 示例（`models/examples`）：`example-system@2026-12-25`（覆盖 protocol-scope §4.3 全部 P0 构造）、`example-ext`、`example-deviations`（P1）。M4 交付时附 `models/manifest.json`（name/revision/namespace/source/sha256/deps）。
- 项目自有服务模型（如需要 `ietf-netconf-monitoring` 状态数据、`ietf-yang-library` 状态）建议由 codec/restconf/netconf 以合成状态树提供（不写入 config datastore），M4 决定具体实现；不得引入 ODL 专有模型作为协议必选项。
- `yang-library`：MVP RESTCONF 提供 `ietf-yang-library:yang-library`（及兼容 `modules-state` 如模型支持）合成数据：module-set-id、modules（name/revision/namespace/conformance-type/schema 文本可用性/features/deviations）、submodules（P1）。状态由 schema 派生，不存 datastore。

---

## 8. 错误模型与映射

### 8.1 `model.Error`

```go
type Error struct {
    Type     ErrorType     // transport | rpc | protocol | application
    Tag      ErrorTag      // invalid-value | data-missing | ...
    Severity ErrorSeverity // error | warning（空默认 error）
    Path     string
    Message  string
    AppTag   string
    Info     map[string]string
    Err      error          // wrapped cause, not serialized
}
```
辅助：`NewError`、`WithPath/WithAppTag/WithInfo/WithSeverity/WithCause`（均返回副本，不修改接收者）、`Error()`、`Unwrap()`、`AsError(err)`（保留 `*Error`，未知错误映射为 `application/operation-failed`）、`HasTag(err, tag)`。标签常量覆盖 RFC 6241 全部错误标签 + `InfoSessionID`。

- 所有层（codec/datastore/RPC/协议）以 `*model.Error` 作为业务错误；Go 运行时错误包装后由 `AsError` 兜底为 `operation-failed`。
- `Error.Path` 使用模块名限定的 `Path.String()` 形式（或协议层在输出时按规则加 prefix；内部统一用 `model.Path.String()` 风格）。
- 多错误（P1）：协议层可收集 `[]*model.Error`；MVP 每请求返回第一个错误（`DataStore`/`Codec` 确定性返回）。

### 8.2 错误标签映射（datastore/codec 必须遵守）

| 场景 | error-type | error-tag |
|---|---|---|
| XML/JSON 语法错误、信封错误、缺少/非法 message-id、错误分帧、重复 JSON 字段 | protocol | `malformed-message` |
| 未知模块命名空间/模块不匹配 | application | `unknown-namespace` |
| 未知节点/叶子/元素（schema 不存在） | application | `unknown-element` |
| 节点形态/Kind 与 schema 不符、载荷 QName 与目标不符、未知 XML 属性（非 operation） | application | `bad-element` / `unknown-attribute`（属性名不能识别时） |
| 缺少必填叶子/必填 choice/list `min-elements` | application | `data-missing` |
| list 条目缺少 key leaf、操作缺必填参数 | application | `missing-element` |
| `create` 目标已存在、重复 key、`unique` 冲突、`create` leaf-list 值已存在 | application | `data-exists` |
| `delete` 目标/值不存在、缺失源 datastore/模块/版本（get-schema） | application | `data-missing` |
| 类型/range/length/pattern/enum/bits/decimal/union 非法 | application | `invalid-value` |
| identityref 未知或未派生；leafref 悬空；instance-identifier 非法 | application | `invalid-value` |
| choice 多 case 冲突；`max-elements` 超出；key 值与路径 keys 冲突 | application | `invalid-value` |
| 写 `config false` 节点 | application | `access-denied` |
| datastore 被他人锁定 | application | `lock-denied`（`Info["session-id"]`=owner） |
| 认证失败/无权限 | protocol | `access-denied` |
| `unlock` 非持有者/未锁；不支持的操作/能力/datastore；`delete-config running`；`format=yin` 未支持；RPC 未注册 | protocol | `operation-not-supported` |
| 消息/请求体超过上限 | protocol | `too-big` |
| `must`/`when` 违反（P1） | application | `operation-failed`（带 `AppTag`/`Message`/`Path`） |
| 内部错误、提交/回滚失败 | application | `operation-failed` / `rollback-failed` |
| kill-session 目标不存在 / 自 kill | application | `invalid-value` |
| get-schema 非法 format 值 | application | `invalid-value` |

说明：XML/JSON 解码器对未知模块（namespace 是已知模块但元素名未定义）映射 `unknown-element`；namespace 本身不属于已加载模块时 `unknown-namespace`。协议层（netconf）负责给错误补充 `error-type`（如请求信封错误用 `protocol`）；datastore 返回的数据错误统一 `application`。

### 8.3 RESTCONF HTTP 状态映射（RFC 8040）

| error-tag | HTTP |
|---|---|
| `invalid-value`、`missing-attribute`、`bad-attribute`、`unknown-attribute`、`missing-element`、`bad-element`、`unknown-element`、`unknown-namespace`、`malformed-message` | 400 |
| `access-denied` | 403 |
| `data-missing` | 404 |
| `operation-not-supported` | 405 |
| `data-exists`、`in-use`、`lock-denied`、`resource-denied` | 409 |
| `too-big` | 413 |
| `rollback-failed`、`operation-failed` | 500 |

非 YANG 错误：认证失败/缺失 → 401（`WWW-Authenticate: Basic realm="lighty"`）；不支持的请求 `Content-Type` → 415；无法满足 `Accept` → 406；HTTP 方法不支持 → 405（无 body 或 `operation-not-supported` 错误体均可，须一致）；未知 URL → 404。错误响应 body 按 `Accept` 编码（无 `Accept` 时 JSON）；`Content-Type` 为 `application/yang-data+json`/`xml`（错误文档的媒体类型按 RFC 8040 用 `application/yang-data+*`）。

NETCONF 错误：`<rpc-reply message-id="..."><rpc-error><error-type>...</error-type><error-tag>...</error-tag><error-severity>error</error-severity>...<error-path>...</error-path><error-message xml:lang="en">...</error-message><error-info>...</error-info></rpc-error></rpc-reply>`；`error-info` 含 `<session-id>`（lock-denied）等；成功无数据操作用 `<ok/>`。

---

## 9. 协议范围：MVP / P1 / P2

### 9.1 NETCONF over SSH（服务端）

- **传输（MVP）**：`golang.org/x/crypto/ssh` 服务端；默认仅 `password` 认证（使用 `Services.Auth`，CLI/SDK 配置单用户 `admin/admin`）；主机密钥：`Config.HostKey`（PEM 解析）或空时启动生成临时 Ed25519 密钥（开发可用；生产需 `--host-key`）；不提供 `none`/公钥认证（公钥 P2）；SSH 算法用 x/crypto 默认安全集（curve25519/ed25519、aes-gcm/chacha20-poly1305、hmac-sha2 等），禁用 legacy；每连接最大消息默认 8 MiB；最大并发会话 256；hello 超时 10s。
- **分帧（MVP）**：hello 始终用 EOM `]]>]]>`；双方 hello 后，若 client 声明 `base:1.1` 则用 RFC 6242 chunked（`\n#<len>\n<data>\n##\n`，多 chunk、零 chunk、长度校验），否则 EOM。server hello 同时声明 `base:1.0` 与 `base:1.1`。message-id 原样回传（XML 转义）；会话内串行处理；未知/重复 message-id 策略：缺失 → `malformed-message`；重复不特别拒绝（按序处理）。
- **能力（MVP 声明）**：`urn:ietf:params:netconf:base:1.0`、`urn:ietf:params:netconf:base:1.1`、`urn:ietf:params:netconf:capability:writable-running:1.0`、`...:candidate:1.0`、`...:validate:1.1`、`...:startup:1.0`、`...:rollback-on-error:1.0`；以及每个已加载模块的 `namespace?module=name&revision=rev[&features=...][&deviations=...]`（RFC 6241 §5.1）。**不声明** `xpath`、`url`、`confirmed-commit`、`writable-startup`（`startup` 能力已覆盖）、`notification`（P1 加入）、`with-defaults`（P1 加入）、`interleave`（P2）。`get-schema` 由 `ietf-netconf-monitoring` 模块能力体现。
- **操作**：
  - `<hello>`（双向，MVP）；`<rpc>` 通用包装（MVP 仅内置操作分发；YANG RPC 调用 **P1**，未注册 → `operation-not-supported`）。
  - `<get>`（MVP）：读 running 快照（MVP 仅 config 数据；无 operational）；subtree filter（RFC 6241 §6：选择/包含/内容匹配，namespace 感知；空 filter = 全部；不匹配 → 空 `<data/>`）；xpath filter 不支持（`operation-not-supported`，未声明 capability）。
  - `<get-config>`（MVP）：`<source>` running/candidate/startup；只返回 config 数据；subtree filter；`<data>`。
  - `<edit-config>`（MVP）：`<target>` running/candidate/startup；`default-operation` merge(默认)/replace/none；**none 的约定**：codec 跳过没有显式 `nc:operation` 的载荷节点，只为带显式 op 的节点生成 `model.Edit`（路径穿过未标注祖先；祖先按该 op 的规则必要时自动创建），因此无需在 `model.EditOp` 中引入"noop"；`test-option` test-then-set(默认)/set/test-only（MVP：三者均经 datastore 校验；test-only 用 `EditOptions.TestOnly`；test-then-set 与 set 行为一致因写路径必校验）；`error-option` stop-on-error(默认)/rollback-on-error（MVP，原子语义下等价；失败返回原错误）/continue-on-error（P1）；`nc:operation` = merge/replace/create/delete（remove P1）属性可出现在任意载荷节点（接受 base 1.0/1.1 命名空间）；映射为 `model.Edit`（§6.2）；锁检查；成功回 `<ok/>`。
  - `<copy-config>`（MVP）：source = `<config>`(内联配置) / running / candidate / startup；target = running/candidate/startup；target=running 允许；原子替换；锁检查；`<url>` P2（不得实现本地文件读取，除非明确白名单）。
  - `<delete-config>`（MVP）：target startup 或 candidate（`Clear` 语义）；running → `operation-not-supported`。
  - `<lock>`/`<unlock>`（MVP）：`<target>` 之一；错误映射 §6.3/§8。
  - `<validate>`（MVP）：`<source>` running/candidate/startup；调用 `DataStore.Validate`；成功 `<ok/>`。
  - `<commit>`（MVP）：candidate → running；原子、校验、锁检查；`confirmed`/`confirm-timeout`/`persist`/`persist-id` 与 `<cancel-commit>` 为 P1（MVP 收到 `confirmed` → `operation-not-supported`）。
  - `<discard-changes>`（MVP）：candidate := running；成功 `<ok/>`。
  - `<close-session>`（MVP）：优雅结束，释放锁/订阅，回 `<ok/>` 后关连接。
  - `<kill-session>`（MVP）：`<session-id>`；不存在/非数字 → `invalid-value`；自身 → `invalid-value`（或 `access-denied`，文档/实现一致）；目标会话被强制断开并释放锁；发起方 `<ok/>`。
  - `<get-schema>`（MVP）：`identifier`（必填）、`version`（可选；缺省=已加载修订）、`format`（缺省 `yang`；`yang` 返回 `Module.Source` 文本；`yin` → `operation-not-supported`；其他值 → `invalid-value`）；未知模块/版本 → `data-missing`；返回 `<data>` 文本（RFC 6022 格式）。
  - **P1**：`<rpc>` YANG RPC 分发（`RPCService`）、action、`<create-subscription>`/`<notification>`（RFC 5277；NETCONF stream；`eventTime`；`interleave` P2）、`confirmed-commit`/`cancel-commit`、NMDA `get-data`/`edit-data`（RFC 8526）、`with-defaults`（RFC 6243）、NACM/ACL（P2）。RESTCONF 与 NETCONF 共享同一 `Notifier`/事件模型与流注册（P1）。
  - **P2**：`url`、xpath filter、TLS（RFC 7589）、call-home（RFC 8071）、RFC 8639/8650 动态订阅、YANG Push（RFC 8641）、schema mount。

### 9.2 RESTCONF（服务端）

- 基础路径 `/restconf`（`Config.BasePath`，空则默认）；`GET /.well-known/host-meta`（RFC 6415，返回指向 `/restconf` 的 Link；MVP 不要求认证）。
- **端点**：
  - `/restconf/data/{path}`：MVP CRUD（GET/POST/PUT/PATCH merge/DELETE）；`/restconf/data` 根 GET（返回所有顶层配置数据，空则 `{}`/空 XML 文档）。路径语法：顶层节点 `module:name`（必填模块名）；list：`list=key` 或多 key `list=k1/k2`（URL 编码，key 按 schema 顺序）；leaf-list：`leaf-list=value`；嵌套容器/list 条目；非法编码/语法 → 400 `malformed-message`/`invalid-value`；合法但不存在 → 404 `data-missing`。
  - `/restconf/operations`：MVP GET 返回已定义 RPC 的目录（`ietf-restconf:operations` 结构）；`/restconf/operations/{module}:{rpc}` POST 调用 **P1**（经 `RPCService`）；action `/restconf/data/.../{action}` **P1**。
  - 数据 `ietf-yang-library:yang-library`（MVP 合成状态，见 §7.3）；`ietf-restconf-monitoring:restconf-state`（P1）。
  - `/restconf/streams`、`/restconf/streams/{stream}` + `Accept: text/event-stream` **P1**（SSE/RFC 8040 通知；RFC 8639/8650 P2）。
  - `/restconf/yang-library-version`、schema 下载（`application/yang`）P2；HEAD/OPTIONS P1；ETag/If-Match P2。
- **方法语义**：
  - GET：读 running 快照；`content=config|nonconfig|all`（MVP；无 operational 时 `nonconfig` 返回空数据文档，`config`/`all` 返回配置数据）；`depth=N`（MVP：1=仅直接子节点；非法 400）；`fields=...`（MVP 基本投影子集：`node1,node2(...)`，保留 list key 与必要节点；非法 400）；`filter=...`（MVP 基本 XPath 子集：绝对路径、谓词 `=`/`!=`、`and/or/not/contains`；无法解析 400；完整 XPath P2）；`with-defaults`（P1）；`pretty-print`（P2）。不存在 → 404 `data-missing`。
  - POST：向 list 或容器创建子资源（`OpCreate`；list 条目 key 来自 body；已存在 409 `data-exists`；成功 201 + `Location` 指向新资源）。RPC/action 调用见上（P1）。
  - PUT：对目标做 `OpReplace`（不存在则创建 201，存在替换 204；URL keys 与 body keys 不一致 → 400 `invalid-value`；leaf-list 整组替换；list 条目 PUT 替换单条目）。目标被锁 → 409 `lock-denied`。
  - PATCH（`application/yang-data+json/xml`）：对目标做 `OpMerge`；目标必须存在（否则 404 `data-missing`）；成功 204（不得部分应用，失败原子不变）。`application/yang-patch+json/xml`（RFC 8072）**P1**（多 edit 原子执行；`patch-id`/`edit-id`/`edit-type`/`target`/`value`；响应 `yang-patch-status`）。
  - DELETE：删除目标（叶子/容器/列表条目/leaf-list 值）；成功 204；不存在 404 `data-missing`。
  - 成功状态码：GET 200 + body；POST 201 + `Location`；PUT 201/204；PATCH 204；DELETE 204。`Content-Type` 响应 `application/yang-data+json` 或 `+xml`（按 `Accept`；无 `Accept` 默认 JSON）。
- **媒体类型与协商**：请求 `Content-Type` 必须是 `application/yang-data+json` 或 `application/yang-data+xml`（RFC 8072 的 `application/yang-patch+*` 为 P1）；否则 415。`Accept` 需包含可提供的类型（支持 `*/*`、`application/*`、q 值简单处理；无 `Accept` 默认 JSON）；无法满足 406。错误体编码与 `Accept` 一致。字符集 UTF-8；URL percent-decoding。
- **认证**：`Services.Auth != nil` 时所有 `/restconf/**` 要求 HTTP Basic（MVP 单管理员）；失败/缺失 401；`/.well-known/host-meta` 豁免；`Services.Auth == nil` 不认证（仅嵌入/测试，CLI 默认启用）。
- **错误**：§8.2/§8.3；RFC 8040 标准错误标签；未知方法 405；请求体超限 413。
- **RESTCONF 写路径与锁**：使用 `SessionID("restconf")`，锁冲突 409 `lock-denied`；POST/PUT/PATCH 校验由 datastore 统一完成；响应仅在所有 edit 原子成功后返回。

### 9.3 RPC 与通知（P1 预留，不改变 MVP 契约）

- RPC：`api.RPCService`；NETCONF `<rpc>` 按 QName 查 `Schema.RPC`/`Schema.Actions`；RESTCONF `/operations/{rpc}` 与 action 调用；输入/输出编解码约定见 §5.3；未注册 → `operation-not-supported`；参数校验由 codec（类型/必填）+ 注册处理器负责。
- 通知：`api.Notifier`/`Subscription` + `model.Event`；数据变更事件由 datastore 发布（写入成功后的 running/candidate 变化）；NETCONF `create-subscription`（NETCONF stream，P1）与 RESTCONF SSE `/restconf/streams`（P1）复用同一事件总线与过滤语义（subtree filter 由协议层实现）；慢客户端丢弃（有计数可加）；P1 再细化事件粒度/过滤/重放（RFC 5277 replay、RFC 8639/8650 P2）。

---

## 10. 性能设计要点与基准契约

### 10.1 设计要点（映射到预算）

| 手段 | 影响的指标 |
|---|---|
| 单一静态二进制，直接 `syscall`/标准库，无 cgo，无 Java/容器启动 | startup_ms、binary_mb、rss_mb |
| 模型内嵌（`go:embed`）+ 手写单遍解析器，编译后丢弃 AST，仅保留紧凑 `Schema` 与 `Source` | startup_ms、yang_parse_ms、rss_mb |
| `SchemaNode.ChildIndex` O(1) 路由；预计算 QName、命名空间、能力 URI | rps |
| COW 不可变快照 + `atomic.Pointer.Load()`：GET 无锁、无复制、无校验 | rps、rss_mb |
| 手写 XML/JSON 编码器直写复用缓冲；GET 路径零反射、尽量零多余分配 | rps、startup_ms |
| NETCONF 会话内串行、多会话并发；SSH 传输少拷贝、每连接缓冲复用 | netconf_rps |
| HTTP keep-alive、`sync.Pool` 复用请求/响应缓冲（谨慎，避免内存滞留） | restconf_rps、rss_mb |
| 写路径校验按 schema 声明顺序短路；不预扫描无关子树（仅在受影响子树/整树校验之间按复杂约束需要） | 写延迟（基准未度量） |
| 默认不加载 OpenAPI/大模型集；构建产物无调试膨胀（发布可用 `-s -w`） | binary_mb、startup_ms |
| 基准运行前无残留进程、端口独占、loopback | 可重复性 |

**说明**：预算中的“NETCONF get 吞吐 万级到数万 rpc/s”按 `get-config`（running、无 filter、小配置）在理想环回多会话下的实测为准；SSH 加解密与 Python/Go 客户端本身可能成为瓶颈。若实测低于目标，优先检查：会话并发数、每会话是否 window=1（可用多连接扩展）、编码分配、是否误触发整树校验/复制、日志级别；不得为达标伪造指标（见 §10.4）。

### 10.2 基准可复现性要求

- 在空闲主机上运行（无其他构建/压测并发）；脚本不做 CPU pinning（可选由执行者用 `taskset`/`nice` 外部控制，结果需注明环境）。
- 每次运行记录主机信息（CPU 型号/核数、内核、Go 版本）到备注/提交信息，不写入 `METRIC` 行。
- 所有端口为 loopback：bench 使用 `127.0.0.1:18300`（NETCONF）与 `127.0.0.1:18181`（RESTCONF），可用环境变量覆盖以避免冲突。
- 重复：startup/rss/yang 默认 5 次；吞吐默认 3 次；**每个指标取中位数**（`statistics.median`，偶数样本取中间两值平均）。
- 失败策略：任一阶段失败（构建、模型加载、READY 超时、seed 失败、loadgen 非零退出/出现 errors、服务非正常退出）→ 不打印任何 `METRIC` 行，stderr 输出原因，退出码非 0。**严禁在故障时输出 0/占位数字。**

### 10.3 固定契约：`bash scripts/bench.sh`

从仓库根执行 `bash scripts/bench.sh`。脚本先构建 `bin/lighty`（`go build -o bin/lighty ./cmd/lighty`）与 `bin/lighty-bench`（`go build -o bin/lighty-bench ./bench/loadgen`），再运行 `python3 bench/harness.py`。

**成功时 stdout 的最后 6 行**（顺序固定；此前不得输出其他内容到 stdout；诊断一律 stderr）：

```
METRIC startup_ms=<float>
METRIC rss_mb=<float>
METRIC binary_mb=<float>
METRIC netconf_rps=<float>
METRIC restconf_rps=<float>
METRIC yang_parse_ms=<float>
```

（契约要求“至少含”这 6 项；将来新增指标只能作为额外的 `METRIC` 行放在这 6 行**之前**，且必须同步更新 `bench/README.md` 与本表。值均为十进制数字，不带单位；`*_ms`/`*_mb` 保留 2 位小数，rps 取整。）

**测量定义**（实现：`bench/harness.py`；必须在后续迭代保持一致）：

| 指标 | 测量方法 | 重复与取值 |
|---|---|---|
| `startup_ms` | 从 `subprocess.Popen` 前一刻（`time.monotonic()`）开始计时，启动 `bin/lighty serve --models $BENCH_MODELS --netconf-addr ... --restconf-addr ... --username ... --password ...`，逐行读取 stdout，收到精确行 `LIGHTY READY` 即停表（毫秒）。包含进程 spawn、Go 运行时初始化、模型加载/编译、两个监听绑定；每次为全新进程（冷启动）。READY 后 `SIGTERM` 优雅关闭并校验退出码 0，再开始下一次。 | `BENCH_REPEAT`（默认 5）次；取中位数 |
| `rss_mb` | 在上述每个 startup 运行收到 `LIGHTY READY` 后等待 250 ms（`BENCH_RSS_SETTLE`），读取 `/proc/<pid>/status` 的 `VmRSS`（kB）换算 MiB（÷1024），随后关闭进程。反映服务就绪后的常驻内存（不含压测期间增长）。 | 同一 `BENCH_REPEAT` 次；对该组样本取中位数 |
| `binary_mb` | `bin/lighty` 的文件大小（字节）÷ 1024 ÷ 1024（MiB）。默认 `go build` 产物（无 `-s -w`）。 | 单次（确定性） |
| `yang_parse_ms` | 执行完整命令 `bin/lighty yang validate --models $BENCH_MODELS`（`subprocess.run`），用 monotonic 计时，覆盖进程 spawn + 加载内嵌模型与目录模型 + 解析 + 编译 + 输出 + 退出；先做 1 次不计时 warm-up，校验退出码 0；每次测量校验退出码 0。 | `BENCH_REPEAT`（默认 5）次；取中位数 |
| `netconf_rps` | 在启动的同一 `serve` 实例上先通过 RESTCONF PUT 写入固定种子数据（`bench/data/seed.json` 到 `/restconf/data/example-system:system`），然后运行 `bin/lighty-bench --protocol netconf --target <netconf addr> --workers $BENCH_NETCONF_WORKERS --warmup $BENCH_WARMUP --duration $BENCH_DURATION ...`。loadgen 建立 `workers`（默认 16）条持久 SSH/NETCONF 会话（密码认证、hello 完成后），每条会话同步发送 `<rpc><get-config><source><running/></source></get-config></rpc>`（无 filter，每次新 message-id，收到匹配 rpc-reply 且无 rpc-error 计 1 次成功；window=1）。warmup（默认 2s）后开始计时，统计 `duration`（默认 10s）内完成并成功的请求数 ÷ 实际秒数。loadgen 输出一行 `rps=<float> ok=<n> errors=<n> seconds=<s>`；若 errors>0 或 ok==0 则失败（不产出指标）。 | `BENCH_LOAD_REPEAT`（默认 3）次；取中位数 |
| `restconf_rps` | 同一 `serve` 实例上运行 `bin/lighty-bench --protocol restconf --target <restconf addr> --path /restconf/data/example-system:system --workers $BENCH_RESTCONF_WORKERS --warmup ... --duration ...`（HTTP Basic `admin/admin`，HTTP/1.1 keep-alive，`GET`，`Accept: application/yang-data+json`）。`workers`（默认 16）个并发 worker 各自复用连接，统计 200 响应数（非 200 计 errors）。warmup 后计时 `duration` 秒，rps=成功数÷秒数；errors>0/ok==0 失败。 | `BENCH_LOAD_REPEAT`（默认 3）次；取中位数 |

环境变量（`bench/README.md` 同步）：`BENCH_REPEAT=5`、`BENCH_LOAD_REPEAT=3`、`BENCH_WARMUP=2`（秒）、`BENCH_DURATION=10`（秒）、`BENCH_NETCONF_WORKERS=16`、`BENCH_RESTCONF_WORKERS=16`、`BENCH_MODELS=models`、`BENCH_NETCONF_ADDR=127.0.0.1:18300`、`BENCH_RESTCONF_ADDR=127.0.0.1:18181`、`BENCH_SEED_JSON=bench/data/seed.json`、`BENCH_SEED_PATH=/restconf/data/example-system:system`、`BENCH_REST_PATH=/restconf/data/example-system:system`、`BENCH_USERNAME=admin`、`BENCH_PASSWORD=admin`、`BENCH_READY_TIMEOUT=10`、`BENCH_RSS_SETTLE=0.25`。`bench/harness.py` 还接受 `LIGHTY_BIN`/`LOADGEN_BIN` 覆盖（自测用，不属于对外契约）。

种子数据（`bench/data/seed.json`，M4 与 example-system 一起交付）：一份合法的 `example-system:system` JSON 配置（建议含 32 个 interface 条目、若干 leaf-list/嵌套 leaf，总大小数 KB），使 GET 返回有代表性的负载且不触发错误。种子写入失败则整个 bench 失败（保证吞吐指标针对真实数据路径）。

### 10.4 反作弊与诚实性

- 基准必须真实启动 `bin/lighty serve` 并通过真实 SSH/HTTP 协议客户端访问；不得用内存 mock 或内部函数调用替代。
- 失败即失败：无 `METRIC` 行；不得以 0、空响应或跳过阶段产出“通过”的指标。
- 不得为了数字裁剪校验（GET 无校验是设计，写入必须校验）、绕过认证（基准启用 `admin/admin` 认证，loadgen 必须真实认证）、减少 seed 或过滤错误（errors 必须计入并使该轮失败）。
- 报告中注明测量环境；不得直接引用上游厂商口径数字作为本项目结果。

### 10.5 当前状态

- `bench/harness.py`、`scripts/bench.sh`、`bench/loadgen/main.go`（stub）、`bench/README.md` 已就位；harness 已用 dummy 二进制自测输出契约与中位数逻辑。
- 对当前 stub 运行会失败：`yang validate`（stub）在 warm-up 阶段返回退出码 1，脚本输出 0 字节 stdout、退出码 1。真实 `startup_ms/rss_mb/netconf_rps/restconf_rps` 需在组件与 loadgen 落地后测得；**本轮未测真实基准**。

---

## 11. 固定 CLI 契约

构建：

```sh
go build -o bin/lighty ./cmd/lighty
```

### 11.1 `serve`

```sh
bin/lighty serve --models <dir> --netconf-addr 127.0.0.1:8300 --restconf-addr 127.0.0.1:8181 --username admin --password admin
```

- Flags（固定）：`--models <dir>`、`--netconf-addr`、`--restconf-addr`、`--username`、`--password`；另有可选 `--host-key <pem>`（不在固定契约内，额外便利）。
- 默认值：`--netconf-addr 127.0.0.1:8300`、`--restconf-addr 127.0.0.1:8181`、`--username admin`、`--password admin`；`--models` 缺省时仅加载内嵌模型（`models/std`+`models/examples`）；给出时必须存在且为目录（否则退出码 1）。
- `--models <dir>`：递归加载 `*.yang`（含 `models/std`、`models/examples` 若在目录下；同名同修订覆盖内嵌；其余为新增）。加载/编译失败：stderr 诊断，退出码 1。
- 就绪：两个监听绑定成功且开始服务后，向 **stdout** 打印恰好一行 `LIGHTY READY\n`（无前缀/时间戳/额外输出；此后 stdout 不再输出任何内容）。日志/诊断全部去 stderr（`slog` 默认）。
- 生命周期：阻塞等待 `SIGINT`/`SIGTERM`；收到后 graceful shutdown（停止接收、关闭会话、释放锁、5 秒超时），退出码 0；shutdown 出错退出码 1；启动失败（端口占用、模型错误、密钥错误）退出码 1 且不打印 READY。第二次信号可立即终止。
- SSH 主机密钥：未给 `--host-key` 时每次启动生成临时 Ed25519 密钥（客户端需 `StrictHostKeyChecking=no` 或接受新密钥）；生产应提供 PEM。
- 认证：单用户（`--username`/`--password`）用于 NETCONF 密码认证与 RESTCONF HTTP Basic。
- 用法错误（未知 flag/多余参数）退出码 2。

### 11.2 `yang validate`

```sh
bin/lighty yang validate --models <dir>
```

- `--models <dir>` 必填（必须为目录；递归加载）；加载内嵌标准模型 + 目录模型，解析/编译并校验依赖闭包。
- 成功：stdout 打印 `OK modules=<n> module-set-id=<id>\n`（`n`=已加载模块数，`id`=§4.2 的 `ModuleSetID`），退出码 0。
- 失败（缺依赖、语法错误、悬空 augment/leafref、目录不存在）：stderr 输出可定位错误，退出码 1；不输出 `OK`。
- 用法错误退出码 2。
- 该命令同时是基准 `yang_parse_ms` 的计时对象（§10.3）。

### 11.3 `version`

```sh
bin/lighty version
```

- stdout 打印 `lighty <version>\n`（当前 `0.1.0-dev`；`-ldflags "-X lighty-go/pkg/lighty.Version=..."` 可覆盖），退出码 0。
- 多余参数 → 退出码 2。

### 11.4 通用

- 退出码：0 成功；1 运行时/校验失败；2 用法错误。
- stdout 仅承载契约行（`LIGHTY READY`、`OK modules=...`、`lighty <version>`）；其余全部 stderr。
- `lighty help` / `-h` / `--help` 打印用法，退出码 0。
- 当前骨架：`version` 按契约工作；`serve` 因 `server.New` stub 返回退出码 1（stderr `lighty serve: lighty: start: server: not implemented (foundation stub)`）；`yang validate` 因 `yang.Load` stub 返回退出码 1。

---

## 12. 模块并行施工边界

### 12.1 工作流与文件所有权

| 工作流 | 独占目录/文件 | 可立即开工？ | 依赖（只读契约） | 验收/交付 |
|---|---|---|---|---|
| W1 YANG | `internal/yang/**`（`internal/yang/*_test.go` 自测） | 是 | `model`+`api`；内嵌模型由 W7 提供（早期用测试内 YANG） | `Registry.Load` 编译 P0 模型 + example；错误可定位；`make test`、`lighty yang validate` 可用 |
| W2 Datastore+校验 | `internal/datastore/**` | 是 | `model`+`api`；schema 可手建（测试 fixture） | 实现 `api.DataStore` 全语义（§6）；COW、锁、校验、错误映射；`-race` 通过 |
| W3 Codec | `internal/codec/**` | 是 | `model`+`api`；测试可手建 `model.Schema` | 实现 `api.Codec`（§7.1）；XML/JSON 往返、值约束解析、错误文档 |
| W4 NETCONF | `internal/netconf/**` | 是（可用 fake Store/Codec） | `model`+`api`+`x/crypto/ssh` | SSH/hello/分帧/会话/全部 MVP 操作；错误模型；与真实组件联调 |
| W5 RESTCONF | `internal/restconf/**` | 是（可用 fake Store/Codec；`httptest`） | `model`+`api`+`net/http` | 路由/CRUD/协商/content/depth/fields/filter/错误/Basic 认证；联调 |
| W6 Runtime/SDK/CLI | `internal/server/**`、`pkg/lighty/**`、`cmd/lighty/**`（CLI 骨架已定，勿破坏契约） | 可先写装配骨架（等组件签名稳定后接线）；CLI 契约已完成 | 全部组件 | `server.New/Start/Close` 装配、事件总线、静态认证；SDK 5 行启动；CLI `serve` 可用并打印 READY |
| W7 模型与示例 | `models/**`、`examples/**` | 是（YANG 文本可先写，随 W1 能力调通） | 官方 RFC/IANA 文本；W1 解析覆盖 | `models/std` P0、`models/examples/example-system` 等、`manifest.json`、`bench/data/seed.json` |
| W8 基准与 e2e | `bench/loadgen/**`、`e2e/**`、`bench/harness.py`（接口已定，改进须保持契约）、`scripts/bench.sh` | loadgen 可立即实现（独立 Go 客户端）；e2e 等协议落地 | `api`/CLI 契约；可启动真实二进制 | loadgen 两协议；真实 bench 6 指标；e2e P0 用例 |

### 12.2 协作规则（避免冲突）

1. **契约冻结**：`internal/model`、`internal/api` 只读；发现缺字段/方法 → 向架构师提出变更（附用例），由架构师统一改代码+本文+通知；禁止某个工作流私自扩展共享类型或改签名。包内新增导出接口可以，但不得暗示其他包依赖（跨包依赖必须走 `api`）。
2. **不跨目录修改**：每个工作流只改自己表格中的路径；需要对方改动（如 codec 加辅助方法、yang 暴露字段）→ 在 `api`/`model` 之外不得直接依赖，改为在 issue/交接说明中提出。`Makefile`、`README.md`、`docs/ARCH.md`、`.gitignore`、`go.mod` 由架构师维护（新增依赖需架构师批准；只允许标准库与 x/crypto）。
3. **Mock 与测试边界**：各协议包自带 fake `api.DataStore`/`api.Codec`（测试内，不导出到生产包）进行单元测试；集成/e2e 在 `e2e/` 统一做，不在协议包内启动完整 server。
4. **编译断言**：实现包保留 `var _ api.DataStore = (*Store)(nil)`、`var _ api.Codec = (*Codec)(nil)`、`var _ api.SchemaProvider = (*Registry)(nil)`。
5. **错误语义一致**：新错误必须使用 §8 的 tag/type；新增条件先查映射表，缺项联系架构师补表。
6. **日志**：`log/slog`；协议包通过 `svc.Log()` 获取；测试默认不打印 info；禁止 `fmt.Println` 到 stdout（stdout 仅 CLI 契约行）。
7. **并发**：任何共享可变状态必须说明同步方式；包内 `go test -race ./...` 必须通过；禁止在热路径加全局锁。
8. **提交/合并顺序**：每个工作流的 PR 可独立合并（各自目录）；`internal/server` 接线 PR 最后合并；`e2e`/基准验收为最终门禁。合并前必须 `go build ./...`、`go test ./...`、`go vet ./...` 通过。

### 12.3 推荐里程碑（与工作流对应）

- **G0（本轮）**：契约冻结 + 骨架可编译 + CLI/bench 契约 + 文档。（已达成：见 §15 校验）
- **G1（并行）**：W1 YANG 核心 + W3 Codec 基础 + W2 Datastore 核心（可各自合并）；W7 models 开始；W8 loadgen 可先完成。
- **G2（并行）**：W4 NETCONF + W5 RESTCONF 实现 MVP 操作（先用 fake 测通）；W1/W2/W3 补齐 P0 全量（grouping/augment/leafref/union/identityref/choice/示例模型）。
- **G3**：W6 装配接线 + SDK + CLI `serve`；首次真实端到端（RESTCONF PUT → NETCONF get-config）；真实 bench 首测；根据实测调优（不改变契约）。
- **G4**：W8 e2e P0 用例（protocol-scope §5）与模型清单/seed；基准复测；P1（RPC/通知/YANG Patch/SSE/with-defaults/NMDA 等）另立迭代。

---

## 13. 风险与限制

| 风险 / 限制 | 影响 | 缓解 / 决策 |
|---|---|---|
| NETCONF 吞吐受 SSH 加解密与每会话 window=1 限制 | 目标 10k–50k rpc/s 未必在默认 16 会话达成 | 基准可调 `BENCH_NETCONF_WORKERS`；实测为准并在结果中如实报告；优化方向：多会话、缓冲复用、避免全局锁；必要时 P1 才考虑会话内流水线（需重排/关联 message-id） |
| Go 运行时 RSS 基线 + COW 写入峰值 | 常驻接近 30MB 上限 | 空闲测量；模型精简、避免大模型集全开；写路径分配受控；基准实测 |
| default `go build` 二进制含 DWARF，可能接近 15MB | binary 预算超限 | 依赖仅 x/crypto；发布可 `-s -w`；基准度量契约固定默认构建，若超限先裁剪非必要 P1 模型/代码 |
| YANG 语义面大（grouping/augment/leafref/union/identityref/choice/deviation/feature/must-when/XPath） | 实现周期与校验复杂度 | 按 §7.2 明确 MVP/P1/P2；MVP 不实现 must/when 求值与 deviation；编译失败必须可定位；示例模型逐构造验收 |
| leafref 删除联动/跨节点约束 | 事务原子性误判 | 写后全树校验（同一事务视图）；错误带 path；P1 再做增量优化 |
| 无 operational datastore | `get` 无状态数据；`content=nonconfig` 为空 | 明确列为 MVP 限制；P1 NMDA/operational 扩展；`config false` 节点不可写 |
| 仅内存、重启丢数据 | 生产可靠性 | 明确 MVP 限制；`startup` 也仅内存；持久化/快照作为 P1/P2 扩展（不改变接口） |
| 临时 SSH 主机密钥 | 客户端需接受变化密钥；非生产安全 | `--host-key` 提供稳定 PEM；文档提醒；P2 密钥管理/权限 |
| 认证仅单用户 Basic/密码、无 TLS/ACL | 生产安全不足 | MVP 明确为开发/轻量部署定位；TLS/ACL/user store 为 P1/P2；CLI 默认配置认证而非裸奔；`Auth=nil` 仅限嵌入/测试 |
| JSON/XML 规范细节（union 类型、decimal 精度、identityref/instance-id prefix、anydata anyxml） | 互操作失败 | 以 RFC 7951/7950 为准；e2e R-09 往返；anydata/anyxml 跨格式限制（`RawFormat` 与当前编码不同 → 返回 `operation-not-supported`/`operation-failed`，MVP 文档化）；完整转换 P1 |
| RESTCONF fields/filter 复杂、RFC 8072/with-defaults 未纳入 MVP | 部分客户端请求失败 | 明确 MVP 子集；不支持查询参数/媒体类型返回规范 400/415/406；P1 补齐 |
| YANG 官方模型文本来源/修订/许可 | 无法打包或版本冲突 | 从 RFC/IANA 获取，记录 source+sha256（M4 `manifest.json`）；P0 固定 revision；多修订冲突明确报错 |
| 基准噪声（Python harness、共享主机、预热不足） | 指标波动 | 多次中位数；warmup 2s/10s 测量；诊断记录；要求空闲主机；基准脚本不自动伪造通过 |
| `go.mod` 间接依赖 x/sys / go.sum 额外项 | 与“仅 x/crypto”字面要求差异 | 直接依赖仅 x/crypto；x/sys 为 x/crypto 模块元数据要求的间接项；实际构建仅导入 x/crypto 包（`go list -deps` 核实）；已选 x/crypto v0.55 以遵守 go 1.25 |
| 并行施工接口漂移/冲突 | 集成返工 | §12 规则：契约冻结、目录独占、api 聚合、合并顺序、每日 `go build/test` 门禁 |
| 无 `confirmed-commit` / `cancel-commit` | 部分 NETCONF 客户端依赖 | 明确 P1；不声明 capability；收到返回 `operation-not-supported` |
| 无持久化锁/会话 | 重启清空 | 符合内存模型；文档说明 |
| 上游 lighty 资料多为静态阅读、未实测 | 引用性能数字口径不可靠 | 不把厂商数字当目标；本项目自行基准（lighty-baseline 已强调）；protocol-scope 仅作范围依据 |

---

## 14. 关键决策摘要（便于评审与回溯）

1. **QName 用 module 名**（非 prefix/namespace），运行时统一、无歧义；prefix/xmlns 只在 codec 边界转换。
2. **Value = Kind + 规范词法字符串**，使值可比较、跨协议精确（decimal/int64/uint64）、JSON 类型通过 Kind 保留；避免 `any` 类型推断不一致。
3. **数据树按 schema 塑形**（Container/List/ListEntry/Leaf/LeafList/Any），列表条目独立切片；节点携带 `Def *SchemaNode`，编解码/校验 O(1) 定位 schema；存储节点 `Op` 恒为 `OpNone`。
4. **Choice/case 不进入数据/路径/线格式**，`ChildIndex` 穿透展开；choice 互斥由校验保证。
5. **COW 不可变快照 + 原子指针发布 + 引擎级写互斥**：读无锁、事务天然原子/回滚、`Snapshot` 可长期持有；以写分配换读吞吐（读主导场景）。
6. **锁按会话属于 datastore**；`SystemSession` 绕过、空会话不能加锁；RESTCONF 以 `"restconf"` 会话遵守锁；commit 检查 running+candidate；断连释放。
7. **MVP 无 operational datastore**；running/candidate/startup 仅内存；`config false` 不可写；`get`=config 数据；重启为空。
8. **错误统一为 `model.Error`**（type/tag/path/message/app-tag/info），一处映射表驱动 NETCONF/RESTCONF 输出；未知错误兜底 `operation-failed`。
9. **NETCONF 角色为服务端**；MVP 能力 = base 1.0/1.1 + writable-running + candidate + validate + startup + rollback-on-error + 模块能力；RPC/通知/confirmed-commit/NMDA/with-defaults 为 P1；TLS/url/xpath/call-home 等 P2。
10. **RESTCONF MVP** = host-meta + data CRUD（GET/POST/PUT/PATCH merge/DELETE）+ JSON/XML + content/depth/fields/filter 子集 + RFC 8040 错误 + Basic + yang-library；operations POST/actions/YANG Patch/SSE 为 P1；TLS/ETag/schema 下载 P2。
11. **统一 `api.Services` 依赖注入**；协议包只依赖 `api/model`；`internal/server` 唯一装配点；SDK/CLI 薄封装。
12. **CLI/bench 契约硬编码进脚本与文档**：stdout 纯净（READY / OK / version），日志 stderr；bench 失败不输出 METRIC、严禁占位数字。
13. **依赖最小化**：仅 `golang.org/x/crypto/ssh`（v0.55.0，兼容 go 1.25），其余标准库；`go.mod` 的 `go 1.25.0` 为 go 1.25 工具链规范写法。
14. **本轮只做地基**：contracts + stubs + CLI 骨架 + bench harness；不实现业务；所有 stub 明确返回 not implemented。

---

## 15. 第 1 轮已执行校验（基础事实）

- `go build ./...`：通过（见交付结果）。
- `go test ./...`：通过（`internal/model` 单元测试；其余无测试文件）。
- `go vet ./...`：通过。
- CLI 烟雾：`bin/lighty version` → `lighty 0.1.0-dev`（exit 0）；`bin/lighty yang validate --models models` → stderr `not implemented`（exit 1）；`bin/lighty serve ...` → stderr `not implemented`（exit 1）；无参数 exit 2。
- 基准：`bash scripts/bench.sh` 对 stub 运行失败且 stdout 为空（exit 1）；`bench/harness.py` 已用 dummy 二进制自测，按契约输出 6 行 `METRIC`（含中位数规划）。真实基准未测（组件为 stub）。
- `git`：已初始化并提交初始提交（`reference/`、`bin/`、`.zcode/` 被忽略）。

---

*本文与 `docs/research/*.md` 共同构成后续实现的规格来源；实现过程中发现的规格差异必须回写本文或记录在对应 e2e 用例中，不得静默偏离。*
