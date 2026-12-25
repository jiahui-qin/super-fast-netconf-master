# lighty-go 架构与契约（ARCH）

- 状态：**第 4 轮：独立复核修复与契约闭合**（独立复核 8 条阻断/高/中项 + 风险项逐条解决；契约冻结；业务实现仍为 stub；新增 `SubtreeFilter`、`Node.ValueOps`、`PathStep.Position`、`OrderedBy`、RFC 7951 64-bit/decimal JSON 字符串规则、XML/RESTCONF 形态与 capabilities 单一来源）。
- 评审反馈处理索引：
  - 第 2 轮：标量值层 §5.5；MVP 验收门禁 §9.4；RPC 注册/内置示例处理器 §5.1/§9.3/§12.1；SSH subsystem/分帧/主机密钥 §9.1/§10.3；EditAttrs+default-operation=none §5.3/§9.1；leafref 目标类型 §4.2/§7.1；StateProvider §5.1/§9.4；Codec Append/To 与视图/响应上限 §5.3/§3.6；多修订加载 §7.2/§7.3；example-system P0 §7.3；RESTCONF XML 根信封 §9.2；认证单一来源 §2.3/§3.5；Replace Def/Op 归属 §6.2/§6.4；SDK 实际地址 §11.5；NETCONF 默认值 §9.1；bench env/精确定义 §10.3/§10.5；风险 §13。
  - 第 3 轮：嵌套 union JSON §5.5/§7.1（`jsonCompatible` 对 union 放行、递归成员选择）；example-system `max-elements 64` + 32-interface `bench/data/seed.json` + `bench/test_seed.py`；XML prefix→module helper；LeafRefPath 语法/AST/求值规则；e2e 端口策略；`example-p1:ping`；`Default/HasDefault/Defaults`；严格 decimal/空白；`OpRemove`；yang 可 import value + value 修复流程；`content=config` 状态路径 404；harness 严格校验；`test-option=set` 拒绝、`delete-config` 仅 startup；fmt 含 e2e；G1 先模型/seed。
  - 第 4 轮（独立复核）：**NETCONF subtree filter** 专用 `model.SubtreeFilter` + W4 `netconf.ParseSubtreeFilter` 授权（§9.1/§5.3/§4.4，不经过严格 codec）；**RFC 7951 §6.1 64-bit/decimal JSON 字符串**（`KindInt64/KindUint64/KindDecimal`；§4.1/§5.5/§7.1）；**ietf-datastores 提升 P0** 与 import 闭包（§7.3、`models/std/README.md`）；**leaf-list 逐值 nc:operation** `Node.ValueOps`（§4.3/§6.2/§7.1/§9.1）；**binary 严格 base64 拒 CR/LF**（§5.5/§7.1）；**instance-identifier 双引号与 `[pos]`**（`PathStep.Position`、codec helper；§4.1/§5.5/§7.2）；**ParseDefault 增加 prefix 映射** + 更正 registry/README（§5.5/§7.2）；**`OrderedBy`** 字段（§4.2/§6.5/§7.2）；**相对 augment/leafref fixture**（example-system + `example-augment`，§7.3）；`EditOptions.TestOnly` 改 MVP；**leafref 相对 `..` 的 NodeList 透明层规则**（§6.5）；**RESTCONF list/leaf-list XML/JSON 与 POST/PUT/PATCH 形态、content 状态码**（§9.2）；**capabilities 单一来源** `netconf.Capabilities/ModuleCapability`（§5.1/§9.1/§9.4）；**JSON number 词法严格性**（§5.5/§7.1）；**LeafRefPath 相对路径强制 `../`**（§7.2）；风险/决策/校验更新（§13/§14/§15）。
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
| 共享标量值层 | `internal/value`：Parse/ParseJSON/Validate/EffectiveType/ParseInstanceID/ParseLeafRefPath/ParseDefault；嵌套 union、严格词法（含 RFC 7951 int64/uint64/decimal 字符串、JSON number 词法、base64 拒 CR/LF、instance-id 双引号/`[pos]`）、leafref 目标类型、LeafRefPath AST；codec/datastore/netconf/restconf/yang 唯一调用入口（§5.5） | MVP（地基） | **已实现+单测**（第 4 轮修正 RFC 7951/严格词法/pos/double-quote/prefix default） |
| YANG 解析与 schema 编译 | YANG 1.0/1.1 核心（见 §7.2）；import/修订解析；错误可定位；设置 `Type.LeafRefTarget`、预编译 `Pattern.Re`、填充 `Module.Features`、规范化 `Default/HasDefault/Defaults` 与 `LeafRefPath`；内嵌 example-system（max-elements 64）可加载 | MVP | stub（契约已定；W1 可 import value） |
| 内存 datastore | running/candidate/startup；原子 commit/rollback；validate；discard；lock/unlock；数据校验；删除联动由整树校验保证 | MVP | stub |
| NETCONF over SSH 服务端 | SSH `subsystem netconf`；hello、get、get-config（含 permissive subtree filter）、edit-config（含 remove、leaf-list 逐值 op）、copy-config、delete-config、lock、unlock、validate、commit、discard-changes、close-session、kill-session、get-schema；`<get>` 合并 StateProvider 状态；Capabilities 单一来源 | MVP | stub（filter/默认值/转换契约已定） |
| NETCONF `<rpc>`（YANG RPC）与通知/订阅 | `RPCRegistry`+`RPCHandler`、内置示例处理器（`example-system:reset-interface`、`example-p1:ping`）；RFC 5277 `create-subscription`、NETCONF stream | **P1** | 注册表/事件总线/内置处理器**已实现+单测**；协议分发 P1 |
| RESTCONF HTTP 服务端 | RFC 8040 CRUD、JSON/XML（list/leaf-list 形态与 POST/PUT/PATCH body 固定）、content/depth/fields/filter（子集）、错误模型、Basic 认证、yang-library/netconf-state（经 StateProvider）、`/restconf/data` XML `<data>` 根 | MVP | stub |
| 合成状态（yang-library/netconf-state） | `api.StateProvider` 由 `internal/server` 实现（§9.4 字段归属）；NETCONF get 与 RESTCONF content=nonconfig/all 使用 | MVP | 接口+空实现骨架；字段/路径契约已定 |
| RESTCONF rpc/action、YANG Patch、SSE/streams | `/operations/{rpc}`、action、RFC 8072、RFC 8040 SSE | **P1** | 仅接口/事件类型 |
| 单二进制 CLI | `serve` / `yang validate` / `version`（固定契约见 §11） | MVP | 参数/输出/退出码/空凭据与目录校验已实现；业务返回 not implemented |
| 可嵌入 SDK | `lighty.Start(cfg, opts...)` / `StartContext(ctx, cfg, opts...)`（约 5 行）+ `Stop/Close`；返回实际绑定地址；`DisableAuth`/`Logger`；公开 `DataStore` 访问 | MVP | 已实现+单测（§11.5；控制器类型名 `Controller`，避免与数据树 `Node` 冲突） |
| 内置标准 YANG 模型与示例 | `models/std` + `models/examples` + `embed`；最小 P0 `example-system@2026-12-25.yang`（max-elements 64）已提交；32-interface seed 已提交 | MVP | 最小 P0 示例+seed 已提交；标准模型/P1 伴生待 M4 |
| 基准 | `bash scripts/bench.sh` + 6 个 `METRIC`（§10）；harness 自测可重复；seed 契约测试 | MVP | harness 严格校验 + 8 用例自测 + seed 4 用例已实现；loadgen stub；真实运行待组件 |

P1/P2 清单见 §9；**本轮只交付地基和契约（含共享值层、事件总线、RPC 注册表、可复现 harness 自测），不实现协议/YANG/datastore 业务逻辑**（明确要求）。protocol-scope §5.1 的黑盒用例逐条门禁见 §9.4；**research 的 P0 不等于 lighty-go MVP**（例如 RPC/通知按需求为 P1），差异均在 §9.4 显式列出。

### 1.3 非目标（明确不做）

- **Java / OSGi / Karaf / ODL / yangtools / MD-SAL / Pekko / Netty**：全部不引入。
- **集群 / HA / 多节点 / 分布式 datastore**（lighty 的 Pekko 集群、Helm 3 节点等）：MVP 单进程单节点。
- **gNMI、BGP、SNMP、OpenFlow、PCEP、AAA-RBAC/用户管理/Shiro/H2**：不在范围（lighty 仓库本身也没有 SNMP/OpenFlow）。
- **OpenAPI 文档/Explorer**、**call-home**、**NETCONF over TLS**、**confirmed-commit / cancel-commit**、**NMDA `get-data`/`edit-data`**、**YANG Push**、**schema mount**、**YIN 输入**、**完整 XPath 1.0**、**ACL/ACM**：P1/P2 或不做（见 §9）；架构上留接口，不作为 MVP 门槛。
- **持久化磁盘 datastore / 重启恢复**：本 MVP 三个 datastore 均内存态；重启后为空（`startup` 也是内存态）。见 §13。
- **用户 operational 数据树**：MVP 不建可写的 operational datastore，也不存储任意 `config false` 数据；`config false` 节点不可写。但 MVP **提供合成的 state 数据**（`StateProvider`：ietf-yang-library、ietf-netconf-monitoring/netconf-state 的 capabilities+schemas），用于 NETCONF `<get>` 与 RESTCONF `content=nonconfig/all`（见 §5.1/§9.4）。完整 operational 模型数据/NMDA 为 P1。
- **与 lighty Java 配置格式/ODL 模型（network-topology、netconf-node-topology 等）兼容**：不照搬；保留协议与数据语义。
- **CLI 配置文件（JSON）**：MVP 仅 flags；`--host-key` 是固定契约之外的唯一可选 flag。
- **Java binding / 代码生成**：运行时直接解析与编码。

### 1.4 与上游 lighty 的角色差异（重要）

调研（`docs/research/protocol-scope.md` §0.1）确认：上游 lighty 是 **RESTCONF 北向服务端 + NETCONF 南向客户端**，没有 NETCONF 服务端，也没有 `candidate/startup/commit/discard/get-schema` 实现。本项目按需求实现 **NETCONF 服务端（北向）+ RESTCONF 服务端（北向）+ YANG/datastore 共同底座**；NETCONF 客户端（南向）不在范围。`docs/research/protocol-scope.md` §5 的黑盒用例（N-*、R-*、Y-*、X-*）是验收来源，但按 §9.4 的逐条门禁表划分 MVP/P1/不适用（研究文档的 P0 标记不是本项目 MVP 承诺）。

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
                 internal/server (装配、EventBus、RPCRegistry、StateProvider、认证、生命周期)
       ┌──────────┬─────┴─────┬──────────────┬──────────────┐
       ▼          ▼           ▼              ▼              ▼
 internal/yang internal/codec internal/datastore internal/netconf internal/restconf
       │          │           │              │              │
       └──────────┴─────┬─────┴──────────────┴──────────────┘
                        ▼
                  internal/value (标量解析/规范化/校验；仅 model+stdlib)
                        │
                        ▼
                  internal/api  (SchemaProvider / DataStore / Codec /
                                 Notifier+Subscription / RPCService / StateProvider /
                                 Authenticator / Services)
                        │
                        ▼
                  internal/model (QName/Value/Path/Schema/Node/Tree/Edit/Error/Event；仅 stdlib)
```

规则：

1. `internal/model` 与 `internal/api` **只依赖标准库**（`api` 只额外依赖 `model`；`api` 中的 `io`/`slog` 是标准库）。`internal/value` 只依赖 `model` + 标准库。
2. `internal/yang`、`internal/datastore`、`internal/codec`、`internal/netconf`、`internal/restconf` **互不 import**；它们可 import `model` + `api` + `internal/value` + 标准库（`netconf` 额外只允许 `golang.org/x/crypto/ssh`；`yang` 可 import `models` embed）。协议层不 import `codec` 具体实现，只使用 `api.Codec`。
3. 只有 `internal/server`（以及 `cmd/lighty` 的 `yang validate` 子命令）可以 import 具体实现包。
4. `pkg/lighty` 对外公开 API 不得在导出签名中出现 `internal/*` 类型（外部模块无法 import internal）；后续公开数据类型在 `pkg/lighty` 中声明或使用基本类型/别名。
5. 不允许为了“方便”新增共享包；**`internal/value` 是本轮唯一新增共享包**（评审阻断项），已登记所有权（§2.2/§12.1，所有者 W2）。其他共享需求（如公共过滤工具）先更新本文所有权表。
6. 依赖：`go.mod` 直接依赖仅 `golang.org/x/crypto v0.55.0`（`ssh` 需要，选择支持 `go 1.25` 的最新版；最新 v0.62.0 要求 go 1.26，已避免）；`go mod tidy` 列出间接 `golang.org/x/sys v0.47.0 // indirect`（来自 `x/crypto` 的 module 元数据）。`go.sum` 当前包含 `x/crypto`、`x/sys`、`x/term` 的校验和（`x/term` 来自 `x/crypto` 依赖图；另有 `x/net`/`x/text` 仅出现在 `x/crypto` 的 go.mod 中，**不在本项目 go.sum**）。由于环境网络限制，`go list -m all` 未能完整验证（见 §15）；构建实际仅导入 `x/crypto` 包（`go list -deps golang.org/x/crypto/ssh` 核实，无 x/sys）。

### 2.2 包所有权

| 包 / 目录 | 所有者职责 | 允许 import（lighty-go） | 不负责 / 禁止 | 本轮状态 |
|---|---|---|---|---|
| `internal/model/` | 冻结共享类型：`QName`、`Value`（`KindInt64/KindUint64/KindDecimal` + RFC 7951 类别）、`Path`/`PathStep.Position`、`Schema`/`SchemaNode`（`OrderedBy`、`Default/HasDefault/Defaults`）/`Type`、`Node`（`ValueOps`）/`Tree`/`Edit`、**`SubtreeFilter`**、`Error`、`Event`、`Datastore`、`SessionID`、`Encoding`、`ContentFilter`；含 `Type.LeafRefTarget`、`Pattern.Re`、`Path.String` 转义、视图节点规则 | 无（仅 stdlib，含 `regexp`） | 任何业务逻辑、I/O、协议 | **已冻结**；含单测（size/filter/ValueOps/Path/Value JSON 类别） |
| `internal/api/` | 冻结跨包接口与 `Services`：`SchemaProvider`、`DataStore`、`Codec`（含 `EditAttrs`、`Append/To`）、`Notifier`/`Subscription`、`RPCService`（含注册）、`StateProvider`、`Authenticator` | `model` | 具体实现、全局状态 | **已冻结** |
| `internal/value/`（**新增，W2 所有；缺陷 W2 唯一修复**） | 标量值唯一实现：`EffectiveType`、`Parse`、`ParseJSON`、`Validate`、`ParseInstanceID`、**LeafRefPath AST/解析/规范化（`ParseLeafRefPath`）**、**`ParseDefault(schema,t,moduleName,prefixes,lexical)`**；规范化/约束/union（含嵌套 union JSON 类别）/identityref/leafref 目标类型/instance-id（双引号+`[pos]`）/严格词法（RFC 7951 JSON 字符串 64-bit/decimal、JSON number 词法、base64 拒换行） | `model`、stdlib（`regexp`/`base64`/`strconv`/`utf8`） | 数据树遍历、实例存在性（leafref require-instance 由 datastore 用 AST 求值）、YANG 编译、subtree filter 解析 | **已实现+单测**（嵌套 union、leafref→union、LeafRefPath 向量、默认值 prefix、strict JSON/binary、double-quote/pos）；codec/datastore/netconf/restconf/yang 必须只调用它 |
| `internal/yang/` | YANG 1.0/1.1 词法/语法/模块图/修订选择（§7.2 算法）/grouping·uses·augment·typedef 展开/约束编译/`ModuleSetID`；`LeafRefTarget`、`Pattern.Re`、`Module.Features`、**`OrderedBy`**、**`Default/HasDefault/Defaults` 规范化（`value.ParseDefault` + prefix→module 映射）**、`LeafRefPath` 规范化（`value.ParseLeafRefPath`）；实现 `api.SchemaProvider`；`Registry.Load(dirs...)` | **`model`、`api`、`internal/value`**、`models`(embed)、stdlib | 数据树、编码、协议、subtree filter | stub（`Load` 返回 not implemented；义务已写入注释） |
| `internal/datastore/` | 内存 running/candidate/startup 引擎（COW 快照）、原子 Edit/Replace/Clear/CopyConfig/Commit/Discard/Validate、整树校验（调用 `internal/value.Validate`）、leafref 实例存在性（`ParseLeafRefPath` AST，NodeList 透明）、**leaf-list `ValueOps` 逐值操作/`PathStep.Position`**、会话锁、变更事件发布；实现 `api.DataStore` | `model`、`api`、`internal/value`、stdlib | YANG 解析、编解码、协议封装、subtree filter | stub（含 `var _ api.DataStore`） |
| `internal/codec/` | RFC 7950 XML / RFC 7951 JSON 与 `model.Tree`/`Node` 互转；**RFC 7951 类别（int64/uint64/decimal 字符串）**；`Append/To` 流式接口；`EditAttrs` 解析 nc:operation（leaf-list 重复元素聚合为 Values+ValueOps）；RFC 8040 错误文档；值处理委托 `internal/value`；**XML prefix→module helper `ResolveIdentityRefXML`/`ResolveInstanceIDXML`（已实现+单测，双引号/位置兼容）**；实现 `api.Codec` | `model`、`api`、`internal/value`、stdlib | 协议路由/信封、datastore、YANG 解析、标量规则、**subtree filter 解析（W4 自解析，不经 codec）** | codec stub + prefix helper **已实现+单测** |
| `internal/netconf/` | NETCONF over SSH 服务端：SSH `subsystem netconf`、EOM/chunked、hello/能力（`Capabilities()` 单一来源）、会话表、RPC 分发、`EditsFromTree`（default-operation/nc:operation/leaf-list ValueOps）、**`ParseSubtreeFilter`（permissive XML filter 解析，W4 所有，不经 codec）**、锁定调用、错误封装、`get-schema`、`<get>` 合并 StateProvider；默认常量；P1：`<rpc>` 与通知 | `model`、`api`、`internal/value`、`x/crypto/ssh`、stdlib | 数据校验、编解码细节、凭据存储、业务 RPC 实现 | stub；**`Capabilities()/ModuleCapability()` 已实现+单测**；`ParseSubtreeFilter`/`EditsFromTree` 契约已定 |
| `internal/server/` | 运行时装配：加载模型→codec→EventBus→RPCRegistry（+内置示例处理器）→StateProvider→认证→datastore→netconf/restconf；启动/关闭顺序；`EventBus`（`api.Notifier`）、`RPCRegistry`（`api.RPCService`）、`RegisterBuiltinExampleHandlers`、`stateProvider` 骨架、`Config.validate` | `model`、`api`、`internal/value` + 所有具体实现包、stdlib | 协议细节、YANG/数据逻辑 | EventBus/RPCRegistry/内置处理器**已实现+单测**；StateProvider 空实现；Runtime 接线 stub |
| `pkg/lighty/` | 公开 SDK：`Version`、`Config`（含 `DisableAuth`/`Logger`）、`Start(cfg, opts...)`/`StartContext(ctx, cfg, opts...)`、`New` + `Controller.Start/Stop/Close/Wait/NetconfAddr/RestconfAddr/DataStore`（返回**实际绑定地址**）；默认地址/凭据；`normalizeConfig` | `internal/server`、stdlib | 业务逻辑 | **已实现+单测**；公开 DataStore（只暴露公开 `Tree`/`Node` 类型）已实现；RPC 注册/通知发布公开 API 仍 P1 |
| `cmd/lighty/` | CLI 参数解析、空凭据/目录校验、信号、固定输出契约、退出码；`yang validate` 直接调用 `yang.Registry` | `pkg/lighty`、`internal/yang`、stdlib | 业务逻辑 | **骨架已实现+契约单测**（version 可用；其余依赖组件） |
| `bench/loadgen/` | 独立压测客户端（NETCONF/SSH `subsystem netconf`+chunked 与 RESTCONF/HTTP，Go）；不 import `internal/*` | `x/crypto/ssh`、stdlib | 服务端逻辑 | stub（flag/传输契约已定） |
| `bench/harness.py`、`bench/test_harness.py`、`bench/test_seed.py`、`bench/README.md`、`bench/data/seed.json`、`scripts/bench.sh`（**W8 所有**） | 基准编排/文档/种子/可复现自测：构建、6 项指标、中位数、精确 READY 匹配、严格 stdout/OK/loadgen 校验、`METRIC` 输出；seed 契约测试（32 interfaces、hostname、max-elements） | Python 3 标准库 / bash | — | harness+8 用例自测+seed 4 用例**已实现并运行**；`bench/data/seed.json` 已提交（32 interfaces）；真实运行待组件 |
| `models/` | `models.go`（`go:embed std examples`）；`std/` 标准模型（M4；**P0 含 ietf-datastores@2018-02-14**）；`examples/example-system@2026-12-25.yang`（最小 P0，max-elements 64，绝对/相对 leafref，**相对 augment**）+ **`example-augment@2026-12-25.yang`（绝对跨模块 augment）** + P1 伴生（M4）；`manifest.json`（M4）；修订算法见 `models/README.md` | — | — | 最小 P0 示例 + augment fixture 已提交；标准模型待 M4 |
| `e2e/` | 黑盒端到端测试（真实 `bin/lighty serve` + 真实 SSH/HTTP 客户端），`//go:build e2e` 标签；门禁分类见 `e2e/README.md`/§9.4 | 仅测试依赖 | — | `doc.go`+README+门禁表；测试待 G4 |
| `examples/` | SDK 示例、样例数据 | — | — | 占位 README |
| `docs/research/` | 上游调研（只读输入） | — | — | 已完成（前人） |

### 2.3 计划中的装配顺序（`internal/server`，写进契约）

1. 校验 `server.Config`（`validate`）：两个监听地址非空；`DisableAuth==false` 时用户名和密码均非空；`DisableAuth==true` 时忽略凭据。失败返回错误（SDK 先做默认值归一化；CLI 先做用法校验）。
2. `yang.Registry.Load(cfg.Models...)`：加载内嵌 `std`+`examples` + `cfg.Models` 目录（修订选择算法见 §7.2）→ 编译出不可变 `*model.Schema`。
3. `codec.New(schema)`；`events := NewEventBus()`；RPC：`cfg.RPC != nil` 时直接使用，否则 `reg := NewRPCRegistry()` 并 `RegisterBuiltinExampleHandlers(reg, schema, events)`；State：`cfg.State != nil` 时直接使用，否则 `NewStateProvider(schema)`；认证：**唯一来源** `server.Config`——`DisableAuth==true` → `Auth=nil`，否则由 `cfg.Username`/`cfg.Password` 构造静态 `Authenticator`（`crypto/subtle` 常量时间比较）。协议包不再接收任何凭据。
4. `datastore.New(schema, events)`。
5. 解析 `cfg.HostKeyPath`（PEM → `ssh.ParsePrivateKey`）；空则生成临时 Ed25519 主机密钥。
6. `netconf.New(netconf.Config{Addr: cfg.NetconfAddr, HostKey}, services)` 与 `restconf.New(restconf.Config{Addr: cfg.RestconfAddr, BasePath: "/restconf"}, services)`；`services = api.Services{Schema, Store, Codec, Events, RPC, State, Auth, Logger}`（`Logger` 空用 `slog.Default()`，日志写 stderr）。
7. `Start`：先 `netconf.Start`（同步绑定监听），再 `restconf.Start`（同步绑定监听）；任一失败则关闭已启动者并返回错误；记录**实际绑定地址** `netconf.ListenAddr().String()` / `restconf.ListenAddr().String()`（支持 `:0`），`Runtime.NetconfAddr/RestconfAddr` 返回实际地址；两者都返回后 `Runtime.Start` 返回（`cmd/lighty` 此后打印 `LIGHTY READY`）。
8. `Close`：逆序（先 restconf 停止接收/排空，再 netconf 关闭所有会话并释放锁，再 `EventBus.Close`），5 秒超时，幂等。

### 2.4 本轮 stub 的边界

- **已实现并测试的共享地基**：`internal/value` 全部标量规则（含嵌套 union、严格词法、`LeafRefPath` AST）；`internal/codec` XML prefix 解析 helper；`internal/server.EventBus`；`internal/server.RPCRegistry` 与 `RegisterBuiltinExampleHandlers`（`example-p1:ping`）；`server.Config.validate`；`pkg/lighty.normalizeConfig` 与实际地址字段；CLI 空凭据/目录校验与契约测试；`bench/harness.py` + `bench/test_harness.py` + `bench/test_seed.py` + `bench/data/seed.json`。`internal/server.stateProvider` 是返回空树的空实现（字段/路径契约见 §9.4）。
- stub（返回 `ErrNotImplemented`）：`yang.Registry.Load`、`datastore` 全部方法、`codec` 全部方法、`netconf.Start`/`EditsFromTree`、`restconf.Start`、`server.New`/`Runtime.Start`/`Close`、`bench/loadgen`。`netconf.Close`/`restconf.Close`/`ReleaseSession` 为安全空操作。
- `cmd/lighty version` 按契约工作；`serve` 与 `yang validate` 以退出码 1 打印 not implemented 错误（如实失败，不伪造服务/指标）；`serve --username ""`/`--password ""` 退出码 2；`--models` 不存在/非目录退出码 1。
- 可复现自测：`make test-harness`（`python3 bench/test_harness.py` 8 用例 + `python3 bench/test_seed.py` 4 用例）验证 6 行 `METRIC`、中位数/退出码、精确 READY 与额外 stdout 拒绝、OK/loadgen 行格式、失败无 METRIC、seed 合法性；当前 8/8 与 4/4 通过。对 stub 运行 `bash scripts/bench.sh` 在 warm-up 失败、stdout 无 `METRIC`、退出码 1（见 §10.5）。

---

## 3. 并发与内存模型

### 3.1 Schema

- 编译完成后 `*model.Schema` 及所有 `SchemaNode`/`Type` 被视为**不可变**；所有包只读。`yang.Registry.Load` 不得在运行期被并发调用；`Registry` 在 `server.New` 阶段加载完即冻结。
- `SchemaNode.ChildIndex` 是每个节点的 O(1) 数据子节点索引（穿透 choice/case），协议路由/编解码/校验均直接查表，不做反射或遍历搜索（`Children` 仅用于按声明顺序编码与 choice 互斥校验）。

### 3.2 Datastore（核心）

- 每个 datastore 持有**不可变数据树快照**（`*model.Tree`），通过 `atomic.Pointer[model.Tree]` 发布；读取 `Snapshot(ds)` 仅做一次原子 Load，**无锁、零拷贝、返回的树调用方只读**（允许永久持有；后续写入不会修改它）。
- 写入（`Edit/Replace/Clear/CopyConfig/Commit/DiscardChanges/Lock/Unlock`）由引擎级 `sync.Mutex` 串行化（MVP 一把写锁覆盖三个 datastore，简单且足够；若基准显示需要再按 datastore 拆分，接口不变）。
- 写事务采用**路径复制（copy-on-write）**：在快照基础上复制被修改路径上的容器/列表/条目，未触及子树共享。**成本诚实说明**：容器 `Children` map 与列表 `Entries` slice 在任一被修改祖先处需整体复制（O(祖先宽度)），不是 O(depth)；应用完 `[]model.Edit` 后对结果**整树校验（O(N)）**，全部通过才一次性原子发布新快照并递增 version。任何一步失败则丢弃新树，**datastore 完全不变**（天然原子回滚，无需 undo log）。`TestOnly` 只做校验/锁检查，不发布。小规模配置（基准 seed 约 32 interfaces）无碍；大列表写入延迟随树规模线性增长，属 MVP 已知限制（§13），P1 可做增量校验/索引优化而不改接口。
- 视图节点：协议层过滤/投影输出时可构造**只读视图树**（新建被裁剪的容器/列表/条目节点，完整包含的子树直接引用共享快照节点；不得修改共享节点，不得整树深拷贝；见 §4.3）。
- 锁表 `map[model.Datastore]model.SessionID` 位于同一写锁内；读路径不检查锁。锁只在内存，进程重启清空。
- 成功发布后（非 `TestOnly`）在锁外/发布后向 `api.Notifier` 发布 `model.EventDataChange`（P1 语义；MVP 可先不发布，接口预留）；发布绝不阻塞写事务。
- 快照读取不需要 schema 校验（写入时已校验）；`Snapshot` 返回的树可能共享给多个 goroutine 只读，任何层不得 `Node.Clone` 后写回 datastore 之外修改共享节点。
- 内存：每 datastore 一棵树；写操作临时分配路径副本，旧快照被 GC 回收（读者持有期间保留）。空 datastore 仅一个虚拟根容器。

### 3.3 NETCONF 服务端

- 每个 SSH 连接：握手完成（密码认证，凭据仅来自 `Services.Auth`）→ 分配唯一递增 `session-id`（十进制文本，如 `"1"`）→ 立即发送 server hello → 等 client hello（`DefaultHelloTimeout=10s`，超时关连接）→ 进入会话循环。SSH 通道：**必须接受 `subsystem netconf`**（RFC 6242 §4.1）；另接受 `shell` 与 `exec`（命令 `netconf` 或空）以兼容运维工具（§9.1）。
- 会话内：读 goroutine 负责分帧/XML 解析（`DefaultMaxMessageBytes=8 MiB`；**入站超限**：若已知 message-id 先回 `<rpc-error>` `too-big`，然后关闭会话；无法解析 message-id 则直接关闭——不静默丢弃、不冒险续读流）；**同一会话请求串行处理**（严格按接收顺序，回复按序；MVP 每会话 window=1，多会话并发）。写端串行化（互斥/单 writer 通道），保证 `rpc-reply`/`notification` 不交错字节。**出站超限**：用 `api.Codec.AppendTree` 编码到 8 MiB 上限缓冲，超限则改发 `too-big` `rpc-error`（提示使用 filter），会话保持可用。
- 会话表 `map[uint32]*session` 由 `RWMutex` 保护；`kill-session` 通过取消 context + 关闭连接终止目标会话（目标不写回复，发起方收到 `<ok/>`）；kill 自身或不存在/非数字 session-id → `invalid-value`（确定值，§9.1）。
- `close-session`：停止接受新请求，等待在途请求完成，释放属于该会话的所有锁（`ReleaseSession`，委托给 `api.DataStore`）、关闭订阅、回 `<ok/>` 后关闭 SSH；连接异常断开同样必须 `ReleaseSession`。
- 会话并发上限 `DefaultMaxSessions=256`，超出在 hello 之前直接关闭新连接；超时：`DefaultHelloTimeout=10s`、`DefaultIdleTimeout=5m`（每条完整入站消息刷新，超时关闭会话）、`DefaultWriteTimeout=30s`（每条出站消息）。常量定义于 `internal/netconf/server.go`。
- NETCONF 层不做重计算；编码/解码调用 `api.Codec`，数据操作调用 `api.DataStore`，均为并发安全。

### 3.4 RESTCONF 服务端

- 基于 `net/http`：`ReadHeaderTimeout=5s`、`ReadTimeout=30s`、`WriteTimeout=30s`（SSE P1 路径单独设置无 WriteTimeout）、`IdleTimeout=60s`、请求体上限 8 MiB（超限 413/`too-big`）。HTTP/1.1 keep-alive 为默认；MVP 不启用 TLS。
- 响应上限：默认 8 MiB（与 NETCONF 对称；编码到受控缓冲，超限返回 HTTP 500 + error-tag `operation-failed`，message 说明超限并建议使用 depth/fields/filter）；该常量与 NETCONF 上限集中在协议包内。
- 每个请求独立 goroutine；handler 无共享可变状态（只依赖 `api.Services` 与不可变 schema）；`Snapshot` 只读。`content=all`（默认）时用只读视图合并 running 快照与 `StateProvider.State()`（共享节点，不深拷贝）。
- 请求超时/context 传递到 `DataStore` 方法。
- 错误响应编码与 `Accept` 一致；`EncodeErrors` 由 `api.Codec` 提供。
- RESTCONF 写操作使用固定 `model.SessionID("restconf")`（与 NETCONF 数值 session-id 不冲突），因此会遵守他人持有的 datastore 锁（返回 409 `lock-denied`），但自身不持有锁。
- 认证：`Services.Auth != nil` 时所有 `/restconf/**` 要求 HTTP Basic（`/.well-known/host-meta` 豁免）；401 带 `WWW-Authenticate: Basic realm="lighty"`；`Services.Auth == nil`（`DisableAuth`）不认证。

### 3.5 Codec / 事件总线 / 认证

- `codec.Codec` 只持有不可变 `*model.Schema`，方法无共享可变状态，可并发调用；内部可对缓冲区/解码器使用 `sync.Pool`（不得池化 schema/node）。标量规则委托 `internal/value`。编码接口提供 `AppendTree/AppendNode`（追加到调用方缓冲）与 `EncodeTreeTo/EncodeNodeTo`（流式写入 io.Writer）；返回 `[]byte` 的 `EncodeTree/EncodeNode` 仅为便利封装。协议层**拥有**缓冲生命周期：NETCONF 将消息信封与 `Append*` 拼进同一个池化缓冲（上限 8 MiB），写完线后归还；RESTCONF 直接用 `http.ResponseWriter`/受控缓冲，文案输出上限见 §3.4。
- 事件总线 `server.EventBus`（已实现）：`RWMutex` 保护订阅集合；`Publish` 持读锁非阻塞 `select { case ch <- ev: default: /* drop */ }`，**永不阻塞发布者**；`Close` 持写锁关闭通道（与 `Publish` 互斥，不会向已关闭通道发送）；每订阅缓冲默认 256（`Subscribe(<=0)`）；`Close`/`Subscription.Close` 幂等；`Close` 后 `Subscribe` 返回已关闭订阅。事件中的 `Node`/`Tree` 视为只读快照。通知触发入口：`api.Notifier.Publish(model.Event{Kind: EventNotification, QName, Data})`；`Runtime.Notifier()` 暴露该总线（P1 协议分发使用；公开 SDK 通知接口 P1）。
- 静态 `Authenticator`：常量时间比较用户名与密码（`crypto/subtle`）；**唯一来源是 `server.Config`**（`Username`/`Password`/`DisableAuth`），`internal/server` 构造后仅通过 `Services.Auth` 传递；协议 Config 不携带凭据。`Services.Auth == nil`（唯一方式：`DisableAuth=true`）表示禁用认证（NETCONF 接受任意密码，RESTCONF 不校验）；CLI 默认 `admin/admin` 且拒绝空用户名/密码；SDK 两者都空时默认 `admin/admin`，只设其一报错。

### 3.6 内存预算与性能约束

| 项 | 预算/估算 | 说明 |
|---|---|---|
| Go 运行时 + 空进程 | ~3–5 MB RSS | Go 1.25 静态二进制基线 |
| schema（标准 P0 + example） | ~1–3 MB | 紧凑结构体 + `ChildIndex` map；无 AST 保留在运行时（AST 在编译后可丢弃；`Module.Source` 保留 YANG 文本用于 `get-schema`） |
| 每 1000 条 list entry（约 5 leaf/entry） | ~1.2–1.8 MB | 实测 `unsafe.Sizeof(Node{})=176 B`、`PathStep=64`、`QName=32`、`Value=24`（`model_test.TestMemoryFootprint` 记录）；每 entry ≈1 Node(176)+5 leaf×176+5 字符串+Children map(~200–300 B) ≈1.4 KB；含 key 与偏移，仅为量级估算，以基准 `rss_mb` 为准 |
| 空 datastore ×3 | < 200 KB | 三个虚拟根 |
| 每 NETCONF SSH 会话 | ~30–80 KB | SSH 加密状态 + 缓冲 + goroutine 栈 |
| HTTP 并发连接 | 每连接 ~10–20 KB | keep-alive、goroutine 栈 |
| 空闲常驻目标 | **~8–18 MB**（< 30 MB） | 基准实测 `rss_mb` 为准 |

热路径规则（所有模块必须遵守）：
- GET / `get-config` / RESTCONF GET：**不做校验、不做整树深拷贝、不反射**；直接读不可变快照；过滤/投影只构建**只读视图节点**（共享未修改子树，不克隆整棵树，见 §3.2/§4.3）；使用 `api.Codec.AppendTree/AppendNode` 把协议信封与内容拼入单个池化缓冲（或 `EncodeTreeTo` 流式写）；列表查找用 `ChildIndex`/key 匹配，禁止 `fmt.Sprintf`、`reflect`、`encoding/json` 反射编码（JSON 编码器手写，`encoding/json` 仅可用于测试/非热路径）。
- 响应大小受控：NETCONF 与 RESTCONF 均有 8 MiB 出站上限（§3.3/§3.4）；超限返回 `too-big`/`operation-failed`，不得物化超大响应。
- 每请求日志默认关闭（error 除外）；`slog` 默认在 stderr。
- 正则预编译：`Pattern.Re` 由 YANG 编译器在加载期编译（RE2、按 YANG 规则锚定）；验证热路径不再 `regexp.Compile`（`internal/value` 仅对 `Re==nil` 的手工测试 schema 回退编译）。
- 预计算命名空间/前缀/能力 URI 字符串；`strconv.AppendXxx` 替代 `Sprintf`。
- 减少分配：NETCONF 消息缓冲 `sync.Pool`（写完线后归还）；编码器内部临时缓冲池化；XML 解码 tokenizer 每请求一份不复用（或手写）；帧读取用可复用读缓冲（受最大消息限制）。
- NETCONF SSH 加密是吞吐瓶颈：靠多会话并发扩展（benchmark 默认 16 会话、每会话 window=1）；不得在会话内串行化之外再加全局锁（datastore 读无锁）。若实测低于目标，报告需同时给出 workers 数与每会话 rps/延迟分布（§10.2）。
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
  - `KindString`：原字符串；**`KindInt`（int8/16/32）**与 **`KindInt64`**：十进制、无多余前导零（`0` 为 `"0"`）；**`KindUint`（uint8/16/32）**与 **`KindUint64`**：同上无符号；`KindDecimal`：恰好 `fraction-digits` 位小数（如 `"12.50"`）；`KindBool`：`"true"`/`"false"`；`KindEmpty`：`""`；`KindBinary`：严格标准 base64（带填充、无任何空白/CR/LF）；`KindBits`：按位位置升序、单空格分隔的 bit 名；`KindEnum`：枚举名；`KindIdentityRef`：`module:identity`（定义模块名，非 prefix）；`KindInstanceID`：module 名限定规范路径（双引号规范化单引号、`[pos]` 位置保留）；`KindAny`：任意文本。`KindLeafRef` 仅保留给未解析 leafref：**已编译 leafref 的值采用目标类型的 Kind 与规范词法**（leafref→uint32 为 `KindUint` JSON number；leafref→int64 为 `KindInt64` JSON string；leafref→decimal64 为 `KindDecimal` JSON string）。
  - **RFC 7951 §6.1 JSON 表示类别（第 4 轮修正）**：`IsNumber()` **仅** `KindInt`（int8/16/32）与 `KindUint`（uint8/16/32）→ JSON number；**`KindInt64`、`KindUint64`、`KindDecimal` → JSON string**（如 `"123"`, `"12.50"`；RFC 7951 只把 32 位及以下整数作为 number）；bool → JSON bool；`KindEmpty` → `[null]`；其余 → JSON string。union 在解码时按成员类别选定并记录 `Kind`，保证 JSON 往返类型正确（union[int64,uint16]：number→uint16，string→int64）。codec 编码只能依据 `Value.Kind.IsNumber()` 决定 number/string，不得仅凭 schema 类型另判。
  - 构造器：`StringValue/IntValue/UintValue/DecimalValue/BoolValue/EmptyValue/BinaryValue/BitsValue/EnumValue/IdentityRefValue/InstanceIDValue/LeafRefValue/AnyValue`；访问器 `Int64()/Uint64()/Bool()` 带 Kind 检查。**生产代码不得手拼 `Value` 来绕过校验**：值必须经 `internal/value.Parse/ParseJSON/Validate` 产生（§5.5）；手构造仅限测试。
  - **规范化唯一实现是 `internal/value`**（int 去前导零、decimal 补/限小数位、binary base64、bits 按位置排序、union 成员选择、identityref module 限定、leafref 目标类型、instance-id canonical 路径）。codec/datastore/restconf/netconf 不得各自重写。
- `Path []PathStep`，`PathStep{QName, Keys []KeyValue, Value *Value, Position uint64}`：`Keys` 为 list 条目的完整键（按 schema key 声明顺序）或为空（表示整个 list）；`Value` 仅用于寻址单个 leaf-list 值；**`Position`（1-based，第 4 轮新增）用于 RFC 7950 位置谓词 `[N]`**（仅 ordered-by user leaf-list；与 `Value`/`Keys` 互斥）。`Path.String()` 为**统一规范格式** `/mod:node[mod:key='v']/mod:leaf`（leaf-list 值 `[.='v']`；位置 `[N]`；每步与 key 都带模块名；值内 `\`→`\\`、`'`→`\'` 转义；双引号输入规范为单引号）；`Clone/Equal/IsZero`（含 Position）。顶层路径首步必须带模块名。**NETCONF `error-path` 与 RESTCONF `error-path` 统一使用该渲染（§8.1）**，不做 XML prefix 转换；协议层不得另立格式。
- `SubtreeFilter`（第 4 轮新增，见 §4.4）；`OrderedBy`（`OrderedBySystem` 默认/`OrderedByUser`，见 §4.2）。

### 4.2 Schema

- `SchemaKind`：`SchemaContainer/List/Leaf/LeafList/AnyData/AnyXML`（`IsData()` 为真）以及 `SchemaChoice/Case/RPC/Action/Notification/Input/Output`。
- `SchemaNode` 关键字段：
  - `QName`、`Kind`、`Config`（有效 `config true/false`；编译器必须显式设置）、`Mandatory`、`Presence`、`Default string` + `HasDefault bool`、`Defaults []string`、`Units`、`Type`（leaf/leaf-list）、`Keys`（list key 顺序）、`Description`、`When`、`Must`、`Unique`、`MinElements`、`MaxElements`（0=无上限）、**`OrderedBy OrderedBy`**（`OrderedBySystem` 默认 / `OrderedByUser`；list/leaf-list 编译并保留）。
  - **默认值契约（第 4 轮闭合）**：`SchemaNode.Default` 必须是经 `internal/value.ParseDefault(schema, t, moduleName, prefixes, lexical)` 得到的**规范词法值**（identityref 补模块名——例如 example-system 的 `default ethernet` 或 `exsys:ethernet` → `"example-system:ethernet"`；导入前缀如 `if:eth` 按 prefixes 解析；union 选定成员；int/decimal/bool/enum/bits 等规范化）；`HasDefault` 区分"无默认"与默认空串（string/empty）。**W1 必须构建 prefix→module 映射**（本模块 prefix+imports 的 prefix，见 §7.2）并传给 `ParseDefault`；`TestParseDefaultExampleSystem` 覆盖未限定/本模块 prefix/导入 prefix/union/string 保留冒号/非法值。`Defaults []string` 保存 YANG 1.1 leaf-list 多个默认值（规范词法，声明顺序）；MVP 编译并保留。`DefaultCase` 仍为 choice 默认 case 名。W1 不得只存原始字符串或调 `value.Parse` 直接喂未重写前缀。
  - **`OrderedBy`（第 4 轮新增）**：YANG `ordered-by` 编译到 `SchemaNode.OrderedBy`（缺省 system）。MVP 承诺：codec/数据树保留声明/输入顺序；datastore 对 user/system 均按现有顺序+载荷追加顺序存储（`insert`/`point` 查询参数 P2）；仅 `ordered-by user` leaf-list 接受 RFC 7950 位置谓词 `[N]`（§5.5）；`ordered-by` 纳入内嵌模型结构解析/保留清单（§7.2）。
  - `Children []*SchemaNode`：**声明顺序的 schema 子节点**，含 `SchemaChoice`（其 `Children` 为各 `SchemaCase`）与 `SchemaCase`（其 `Children` 为数据节点）；RPC/Action 的 `Children` 包含 `SchemaInput`/`SchemaOutput`；Notification 的 `Children` 为负载数据节点；容器/列表的 `Children` 可含嵌套 `SchemaChoice` 与（P1）嵌套 notification/action（后者分别放 `Actions`/`Notifications`）。
  - `ChildIndex map[QName]*SchemaNode`：**直接数据子节点的 O(1) 索引，穿透 choice/case**（`case` 内节点以其自身 QName 为 key；同一容器内若两个 case 含相同 QName，编译器必须报错——歧义）。`RPC`/`Action` 的 `ChildIndex` 等同其 `Input` 的参数索引（便于 NETCONF 以 rpc 元素根直接解码 input）；`Input`/`Output` 各自的 `ChildIndex` 为参数索引；`Notification` 的 `ChildIndex` 为负载子节点。`Choice` 的 `ChildIndex` 不要求填充（用 `Children` 遍历 cases）。
  - `Actions []*SchemaNode`（container/list 上 YANG 1.1 action，P1）与 `Notifications []*SchemaNode`（嵌套通知，P1）；`Action(q)`/`Notification(q)` 线性查找。
  - `Child(q)`（查 `ChildIndex`）、`Input()`/`Output()`（在 `Children` 中按 Kind 找）。
  - `Parent` 指 schema 父节点（augment 节点的 Parent 是目标父节点，QName.Module 是 augment 模块）。
  - `SchemaInput`/`SchemaOutput` 为合成节点：`QName = {Module: <rpc/action 所属模块>, Name: "input"/"output"}`，`Parent` 为该 RPC/Action，`Children` 为参数；无 input/output 语句时可省略或建成空节点（实现需一致；`RPC.ChildIndex` 仍对应 input 参数）。
- `Type`：`Kind`（19 种内置/组合类型见代码）、`Ranges`、`Lengths`、`Patterns`（`Pattern{Expr, Re *regexp.Regexp, Inverted}`；**`Re` 必须由编译器预编译**——`Expr` 为翻译到 Go RE2 且按 YANG 规则锚定的表达式；`internal/value` 仅对 `Re==nil` 的手工测试 schema 回退编译）、`FractionDigits`、`Enums`、`Bits`、`Union []*Type`、`IdentityBases []QName`、`LeafRefPath`（已把 prefix 解析为 module 名的路径，如 `/exsys:system/exsys:interface/exsys:name`）、**`LeafRefTarget *SchemaNode`（编译期解析的叶/叶列表目标节点，可能跨模块；`internal/value.EffectiveType` 沿它链式解析目标 `Type`，用于 leafref 值规范化/JSON 类别/类型校验）**、`RequireInstance`（默认 true；`HasRequireInstance` 记录 1.1 是否显式出现）。`LeafRefPath` 的精确规范语法、AST 解析入口与测试向量见 §7.2；W1 用 `internal/value.ParseLeafRefPath` 规范化并做静态目标解析，W2 用同一 AST 求值（§6.5）。编译期解析不出 `LeafRefTarget`（路径不指向叶/叶列表）必须报加载错误。
- `Module{Name, Revision, Namespace, Prefix, YangVersion, Imports, Includes, Features, Deviations, Source, Origin, SHA256}`。`YangVersion` 规范化为 `"1.0"`（缺省或 `yang-version 1`）或 `"1.1"`。**`Features` = 全部已声明 feature 名，升序**（MVP 全部启用、不裁剪 schema；P1 可禁用后只列已启用并裁剪）；`Deviations` = 作用于本模块的 deviation 模块名（P1，MVP 为空）。`Source` 为原始 YANG 文本（`get-schema` 用）；`SHA256` 为 `Source` 的十六进制摘要；`Origin` 如 `embedded:examples/example-system@2026-12-25.yang` 或绝对路径。
- `Schema`：`Modules`（按 Name 排序）、`ModuleIndex`（by Name；每个模块名仅保留一个激活修订，选择算法 §7.2）、`Data`/`DataIndex`（顶层数据节点，全部模块）、`RPCs`/`RPCIndex`（顶层 rpc/action）、`Notifications`/`NotificationIndex`（顶层通知）、`Identities`/`IdentityIndex`、`ModuleSetID`。
  - 方法：`Module(name)`、`RootData(q)`、`Identity(q)`、`RPC(q)`、`Notification(q)`、`DerivesFrom(q, base)`（先查 `IdentityIndex`：q 或 base 未知返回 false（含 q==base 的未知情形）；否则 `q==base` 或沿 `Bases` 传递派生）。
  - **ModuleSetID 公式**（`lighty-go/v1`）：对所有 `Modules` 按 `Name` 升序，拼接 UTF-8 行 `"lighty-go/v1 " + Name + "@" + Revision + "\n"`，取 SHA-256 小写十六进制（64 字符）。P1 加入 feature/deviation 时升级版本前缀。
- `Identity{QName, Bases []QName, Description}`；`MustExpr{Expr, ErrorMessage, ErrorAppTag}`；`Range{Min, Max string}`（规范化边界字符串）；`Pattern{Expr, Re, Inverted}`；`Enum{Name, Value}`；`Bit{Name, Position}`。

### 4.3 数据树、Edit、事件

- `NodeKind`：`NodeContainer`、`NodeList`（条目在 `Entries`）、`NodeListEntry`（条目为命名子节点，key leaf 在 `Children` 中）、`NodeLeaf`（`Value`）、`NodeLeafList`（`Values` 有序）、`NodeAnyData`/`NodeAnyXML`（`Raw` + `RawFormat`）。
- `Node` 字段：`Kind`、`QName`、`Def *SchemaNode`、`Op EditOp`、`Value`、`Values`、**`ValueOps []EditOp`（第 4 轮新增，与 `Values` 平行，仅 leaf-list 编辑载荷；`nil` 表示全部继承；非 nil 必须 `len==len(Values)`，否则 datastore `bad-element`；发布节点恒 `nil`）**、`Children map[QName]*Node`、`Entries []*Node`、`Raw []byte`、`RawFormat Encoding`；方法 `ValueOp(i, inherited)` 返回第 i 个值的有效操作（`ValueOps[i]` 非 `OpNone` 用它，否则 inherited）。
  - 约定：`Def` 指向 schema 节点（codec 输出、datastore 存储、StateProvider 输出的节点必设，且与路径解析到的 schema 节点**指针相同**；仅测试可手建 nil Def 的树）。`Node.Op` 仅在传给 `DataStore.Edit` 的**载荷**上有效；**存储/快照中的节点 `Op` 一律为 `OpNone`**。`Node.QName` 与 `Def.QName` 一致（虚拟根 `Tree.Root` 例外：`QName{}`、`Def==nil`、`Kind==NodeContainer`）。`Node.Entry` 的 key 比较依赖**规范化 Value**（`internal/value.Parse` 产生），手拼不同 Kind 的同值（如 `StringValue("10")` vs `UintValue(10)`）不相等且是调用方错误。
  - **只读视图规则**：协议层可构造视图节点（新建被裁剪的 container/list-entry/list 节点，完整包含的子树直接引用共享快照节点）；不得修改共享节点，不得整树深拷贝；视图节点的 `Def` 必须保持原 schema 指针。
  - 方法：`Child(q)`、`Entry(keys []KeyValue)`（按全部 key 匹配条目，顺序查找，key 缺失/值不等不匹配；`keys` 为空返回 nil）、`Clone()`（深拷贝含 Def 指针/Op/Raw）。
  - 构造器：`NewContainer(q)`、`NewList(q)`、`NewListEntry(q)`、`NewLeaf(q, v)`、`NewLeafList(q, vals...)`、`NewAnyData(q, raw, enc)`、`NewAnyXML(q, raw, enc)`。构造函数不设 `Def`（调用方设）。
- `Tree{Root *Node}`；`NewTree()` 创建空虚拟根；`Clone()`；`Lookup(p Path) *Node`：对 list 步带 `Keys` 返回匹配条目，不带 `Keys` 返回 list 节点（只能作为末步继续）；leaf-list 带 `Value` 返回 leaf-list 节点本身；不存在返回 nil。**choice/case 不出现在路径中。**
- `Edit{Path Path, Op EditOp, Node *Node}`：语义见 §6.2。`EditOp`：`OpNone`（继承/存储态；作为 Edit 根操作等价 `OpMerge`；**不得**用来表达 default-operation=none——none 由 `netconf.EditsFromTree` 解析）、`OpMerge`、`OpReplace`、`OpCreate`、`OpDelete`、`OpRemove`（**MVP 支持**，缺失目标静默成功；见 §6.2）。
- `Event{Kind, Time, Datastore, Op ChangeOp, Path, Old, New, QName, Data, Session}`（`EventDataChange`/`EventNotification`/`EventSession`；`ChangeCreated/Modified/Deleted`）。P1 使用；`EventNotification.Data` 为容器节点（`Def`=SchemaNotification，`Children`=负载）；`EventDataChange` 的 `New`/`Old` 为受影响子树只读快照。
- `Error`：见 §8。

### 4.4 `SubtreeFilter`（第 4 轮新增；NETCONF subtree filter 表示）

`model.SubtreeFilter{QName, HasContent bool, Content string, Children []*SubtreeFilter}`（`internal/model/filter.go`）：RFC 6241 §6.1 subtree filter 的专用表示，**独立于 `Node`**——filter 对 schema 未知节点/空数值叶是宽容的，绝不能经严格 `api.Codec.DecodeTree/DecodeNode` 解码。

- 分类（方法 `IsSelection/IsContentMatch/IsContainment`）：selection = 无子元素且无内容（空叶 `<name/>` 为 presence/selection match，匹配任意存在值；容器/list selection 选整棵子树）；content match = 有内容无子元素（`HasContent=true`，Content 为原始文本不 trim）；containment = 无内容有子元素。
- 虚拟根 `QName` 为零、`Children` 为顶层 filter 节点；空根（无 Children）= 全部数据。
- 架构授权：**internal/netconf 负责自解析 `<filter type="subtree">` XML**（`netconf.ParseSubtreeFilter`，permissive parser，W4 所有），不经 codec；语义/错误规则见 §9.1。`api.Codec` 仍是严格数据编解码器。

---

## 5. 冻结契约：`internal/api`

> 代码位置：`internal/api/*.go`。签名以代码为准，以下补充语义。

### 5.1 `SchemaProvider` / `Authenticator` / `RPCService` / `StateProvider` / `Services`

```go
type SchemaProvider interface { Schema() *model.Schema }
type Authenticator interface { Authenticate(username, password string) bool }
type StateProvider interface { State() *model.Tree }

type RPCHandler func(ctx context.Context, target model.Path, input *model.Node) (*model.Node, error)
type RPCService interface {
    RegisterRPC(q model.QName, h RPCHandler) error
    RegisterAction(q model.QName, h RPCHandler) error
    InvokeRPC(ctx context.Context, q model.QName, input *model.Node) (*model.Node, error)
    InvokeAction(ctx context.Context, target model.Path, q model.QName, input *model.Node) (*model.Node, error)
}
type Services struct {
    Schema *model.Schema
    Store  DataStore
    Codec  Codec
    Events Notifier      // optional
    RPC    RPCService    // optional
    State  StateProvider // optional
    Auth   Authenticator // nil => auth disabled
    Logger *slog.Logger  // nil => slog.Default()
}
func (s Services) Log() *slog.Logger
```

- **RPC 注册与调用（P1）**：`internal/server.RPCRegistry` 是 `api.RPCService` 的**具体实现者**（已实现+单测）：`RegisterRPC/RegisterAction` 拒绝零 QName/nil handler/重复 QName（`operation-failed` 注册错误）；`InvokeRPC/InvokeAction` 对未注册操作返回 `*model.Error{Type: protocol, Tag: operation-not-supported}`——这是未知/未注册操作的**默认错误**；handler 返回的非 `*model.Error` 由 `model.AsError` 兜底为 `operation-failed`。`input` 为容器节点，`Def` 为 `SchemaInput`（无参数时可为 nil 或 `Def` 为 RPC 节点）；返回 `output` 容器节点（`Def` 为 `SchemaOutput`；无输出返回 nil）。`target`：RPC 为空路径，action 为 action 所在数据节点路径（action QName 在 MVP/P1 假设全局唯一；若冲突 P1 改为按 schema 路径为键）。注入点：`server.Config.RPC`（非 nil 即使用该服务，可预先注册；nil 则 server 创建 `RPCRegistry` 并调用 `RegisterBuiltinExampleHandlers`）。
- **内置示例处理器（已实现+单测）**：`server.RegisterBuiltinExampleHandlers(svc, schema, notifier)` 在 schema 含对应操作时注册：`example-system:reset-interface` → output leaf `result="ok"`，并在 `notifier != nil` 时向事件总线发布 `example-system:interface-state-change`（`name` 取输入、`admin-state="up"`、`event-time=RFC3339 UTC`）；**`example-p1:ping`** action（P1 伴生模型 `example-p1` 定义，schema 中存在才注册；**QName 是 `example-p1:ping`，不是 `example-system:ping`**——action 归属声明它的模块，`findAction` 按此 QName 查找，output leaf `result` 也在 example-p1）→ output `result="reachable"`。e2e/示例黑盒调用 **CLI `serve`** 时依赖这些内建处理器（CLI 不暴露注册钩子）；需要不同行为时由嵌入方/测试通过 `server.Config.RPC` 传入自定义服务（G4 e2e 可直接在进程内用 server 包或 CLI 内置处理器）。**内置处理器外的 RPC/action 一律未注册 → `operation-not-supported`**。
- **通知触发入口（P1）**：`api.Notifier.Publish(model.Event{Kind: EventNotification, QName, Data})`；`server.Runtime.Notifier()` 返回总线；`EventBus` 已实现+单测。公开 SDK 的通知发布接口为 P1（§11.5）；内置 `reset-interface` 处理器已示范触发路径。
- **StateProvider**：`State()` 返回不可变只读合成状态树（虚拟根；节点 `Def` 指向 schema）；`internal/server.NewStateProvider` 是 MVP 实现者（当前空树骨架，字段/路径契约见 §9.4）。`Services.State` 为 nil 时协议层视为无状态数据。
- `Services` 由 `internal/server` 装配后传入各协议服务器；`Schema/Store/Codec` 非 nil。P1 能力（`Events`/`RPC`）为 nil 时协议层须返回 `operation-not-supported`；`State` 为 nil 时 `get`/`content=nonconfig` 只返回配置数据。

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
type DecodeOptions struct {
    Wrapper   bool // XML root is an envelope (<config>/<data>); children are top-level data nodes
    EditAttrs bool // parse NETCONF nc:operation (base:1.0/1.1) into Node.Op; NETCONF edit-config only
}
type EncodeOptions struct {
    Pretty       bool
    NoWrapper    bool // for SchemaInput/SchemaOutput: emit bare parameters (NETCONF RPC form)
    Content      model.ContentFilter
    WithDefaults string // ""(显式) | explicit | trim | report-all | report-all-tagged (P1)
}
type Codec interface {
    DecodeTree(data []byte, enc model.Encoding, opts DecodeOptions) (*model.Tree, error)
    EncodeTree(tree *model.Tree, enc model.Encoding, opts EncodeOptions) ([]byte, error)
    DecodeNode(data []byte, enc model.Encoding, def *model.SchemaNode, opts DecodeOptions) (*model.Node, error)
    EncodeNode(node *model.Node, enc model.Encoding, opts EncodeOptions) ([]byte, error)
    EncodeErrors(errs []*model.Error, enc model.Encoding) ([]byte, error)
    AppendTree(dst []byte, tree *model.Tree, enc model.Encoding, opts EncodeOptions) ([]byte, error)
    AppendNode(dst []byte, node *model.Node, enc model.Encoding, opts EncodeOptions) ([]byte, error)
    EncodeTreeTo(w io.Writer, tree *model.Tree, enc model.Encoding, opts EncodeOptions) error
    EncodeNodeTo(w io.Writer, node *model.Node, enc model.Encoding, opts EncodeOptions) error
}
```

用法约定（协议工程师必须按此调用，避免重复造轮子）：
- **值规则委托**：codec 解码每个标量必须调用 `internal/value.Parse`（XML）或 `ParseJSON`（JSON），编码前确认值来自 `internal/value`/`Validate`；不得自行实现类型解析/规范化/约束。解码产生的 `Node.Def` 必须指向该路径解析到的 schema 节点（指针相同）；编码载荷时写入 `Node.Op`。**XML 词法不得 trim**：元素文本原样交给 `value.Parse`（非 string 标量的前后空白按 §7.1 严格拒绝）；JSON string token 也是解码后的内容原样传入。
- **XML prefix→module 规范化（第 3 轮阻断项，闭合）**：`value.Parse` 只接受 **module 名限定** 的 identityref/instance-identifier（如 `example-system:ethernet`）；XML 文档里写的是 **prefix**（example-system 的 prefix 是 `exsys`，值形如 `exsys:ethernet`）。**codec 必须在调用 `value.Parse` 之前**，用当前元素作用域内的 `xmlns`/`xmlns:prefix` 声明把前缀解析为命名空间 URI、再经 `schema.Modules` 找到 module 名，并改写为 `module:local`。共享实现：`internal/codec.ResolveIdentityRefXML(schema, scope, lexical)` 与 `internal/codec.ResolveInstanceIDXML(schema, scope, lexical)`（`XMLNamespaceScope` = prefix→namespace URI，来自 codec 的 XML tokenizer 作用域栈；已实现+单测，含 example-system `exsys:ethernet`→`example-system:ethernet`、`/exsys:system/...`→`/example-system:system/...`）；未绑定 prefix / 未知命名空间 → `unknown-namespace`。JSON 侧值本来就是 module 名（`"example-system:ethernet"`），**不得**调用这两个 helper。`ResolveInstanceIDXML` 只改写引号外的 QName token；引号内的谓词/leaf-list 值保持原样，若该 key/leaf-list 的 schema 类型是 identityref，codec 需按该类型再调用 `ResolveIdentityRefXML`。W3 单测必须覆盖 prefix≠module（example-system）与未绑定前缀。
- **EditAttrs（nc:operation 归属，选项 A）**：仅 NETCONF 解码 edit-config `<config>` 时设 `DecodeOptions{Wrapper:true, EditAttrs:true}`（JSON 无 edit 属性）；接受 base:1.0/1.1 命名空间的 `nc:operation`（merge/replace/create/delete/remove）写入 `Node.Op`；无属性 → `OpNone`（"无显式操作"，不是 merge）；非法值 → `bad-attribute`/`invalid-value`；`EditAttrs=false`（RESTCONF XML 请求体及所有其他解码）时任何 `nc:operation` 都是未知属性 → `unknown-attribute`（不做静默忽略）。`default-operation`（merge/replace/none）**不在 codec 内处理**：由 `netconf.EditsFromTree(schema, tree, defaultOp)` 把带 `Node.Op` 的树转换为 []model.Edit（§9.1）。`remove` 在 MVP 支持（datastore `OpRemove`），不是拒绝项。
- **leaf-list 逐值 nc:operation（第 4 轮阻塞修复）**：XML 中同一父节点下重复出现的同名 leaf-list 元素**不得合并丢失**。`EditAttrs=true` 时 codec 必须按文档顺序把每个元素聚合进**同一个** `NodeLeafList`：每个值 append 到 `Values`，对应元素的 `nc:operation`（或 `OpNone`）append 到平行的 `ValueOps`（长度始终等于 `Values`）；不能用一个 `Node.Op` 覆盖全部值。`EditAttrs=false` 的普通数据解码也把重复 leaf-list 元素累积为 `Values`（重复值由校验拒绝）。JSON 无 edit 属性，数组元素全部继承 `Node.Op`（`ValueOps` nil）。datastore 按 `ValueOp(i, inherited)` 逐值应用（§6.2）；`EditsFromTree` 原样传递节点（§9.1）。
- **JSON RFC 7951 类别**：编码必须依据 `Value.Kind.IsNumber()`（仅 KindInt/KindUint）决定 JSON number，其余（含 `KindInt64/KindUint64/KindDecimal`）输出 JSON string；解码 `ParseJSON` 对应：int64/uint64/decimal64 只接受 JSONString，收到 JSONNumber → `invalid-value`。codec 不得按 `TypeKind` 自定义 number/string 规则。
- **subtree filter 不走 codec**：NETCONF `<filter type="subtree">` 由 `netconf.ParseSubtreeFilter`（W4）以宽容规则解析为 `model.SubtreeFilter`（§4.4/§9.1）；禁止用 `DecodeTree/DecodeNode` 解析 filter（否则空数值叶/未知节点会被严格 codec 拒绝）。`<filter type="xpath">` → `operation-not-supported`。
- NETCONF 请求：`<config>` 按上一条解码；`<data>`/filter 用 `DecodeTree(..., Wrapper:true)`（filter 另有子树语义由 netconf 处理）；`<rpc>` 中 YANG RPC 输入用 `DecodeNode(操作元素字节, XML, rpcSchemaNode, ...)`；RESTCONF RPC 输入用 `DecodeNode(body, enc, rpcSchemaNode.Input(), ...)`（body 根为 `<input>`/`"module:input"`）。
- NETCONF 回复：`<data>` 用 `AppendTree(buf, viewTree, XML, opts)` 把内容拼进已写入信封的池化缓冲（或 `EncodeTreeTo` 流式）；RPC output 用 `EncodeNode(outputNode, XML, EncodeOptions{NoWrapper:true})` 取裸参数子元素（NETCONF），RESTCONF 用默认 `NoWrapper:false` 生成 `<output>`/`"module:output"`。
- RESTCONF：GET 单资源用 `EncodeNode(node, enc, opts)`；**`/restconf/data` 根 XML 响应由 restconf 自行包单根 `<data xmlns="urn:ietf:params:xml:ns:yang:ietf-restconf">…</data>`**（空根为自闭合 `<data …/>`），`EncodeTree` 的 XML 输出只是顶层元素片段，不得直接作为 HTTP 响应体（§9.2）；JSON 根为一个对象。写请求体用 `DecodeTree(..., EditAttrs:false)`（顶层单节点/对象）或 `DecodeNode(def)`（嵌套目标已知 schema 节点时）。
- 通知（P1）：`EncodeNode(notifNode, enc, opts)`（`Def.Kind==SchemaNotification`，根为通知元素）；RESTCONF SSE 外壳由 restconf 拼接。
- `EncodeErrors` 仅生成 RFC 8040 `ietf-restconf:errors` 文档；NETCONF 的 `<rpc-reply><rpc-error>` 由 netconf 自行拼装（可复用 model.Error 字段映射，见 §8）。
- 任何编码/解码错误必须是 `*model.Error`（语法错误 `malformed-message`，未知节点/值错误见 §8）。
- 缓冲/流式：`AppendTree/AppendNode` 追加到调用方缓冲（结果必须与 `EncodeTree(nil,...)`/`EncodeNode(nil,...)` 字节一致），使协议层能把信封+内容拼入同一池化缓冲；`EncodeTreeTo/EncodeNodeTo` 可边编码边写（可能已写出部分字节后报错，NETCONF 不得用其直接写裸连接，必须先受上限缓冲或可回滚）。`EncodeTree/EncodeNode` 等价于 `Append*(nil,...)` 的便利封装。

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

`Publish` 非阻塞、慢消费者丢弃事件；缓冲默认 256；`EventBus.Close`/`Subscription.Close` 幂等并关闭 channel（实现与测试见 `internal/server/events.go`、`events_test.go`）。`internal/server` 实现（P1 使用）。数据变更事件由 datastore 在成功写入后发布（P1 语义细化在 P1 迭代补充，不改变接口）。

### 5.5 共享标量值层 `internal/value`（评审阻断项修复；W2 所有）

`internal/value` 是**所有标量类型解析/规范化/约束校验/成员选择的唯一实现**，仅依赖 `model`+stdlib。签名：

```go
type JSONKind uint8
const ( JSONString JSONKind = iota; JSONNumber; JSONBool; JSONNull )

func EffectiveType(t *model.Type) (*model.Type, *model.Error) // 沿 LeafRefTarget 链解析；未解析/环 → operation-failed
func Parse(schema *model.Schema, t *model.Type, lexical string) (model.Value, *model.Error)
func ParseJSON(schema *model.Schema, t *model.Type, kind JSONKind, token string) (model.Value, *model.Error)
func Validate(schema *model.Schema, t *model.Type, v model.Value) *model.Error
func ParseInstanceID(schema *model.Schema, lexical string) (model.Path, *model.Error)
func ParseLeafRefPath(s string) (*LeafRefPath, *model.Error) // 精确语法/向量见 §7.2
func ParseDefault(schema *model.Schema, t *model.Type, moduleName string, prefixes map[string]string, lexical string) (string, *model.Error)
```

- **`Parse`（XML/YANG 词法，严格）**：校验/规范化全部内置类型（string/int/uint/decimal64/bool/empty/binary/bits/enum/identityref/instance-id/union）；union 按声明顺序尝试成员并返回选定成员的 `Value`；leafref 先 `EffectiveType` 再按目标类型解析，返回**目标类型的 Kind/词法**（leafref→uint32 得 `KindUint`；leafref→bool 得 `KindBool`；leafref→enum 得 `KindEnum`）。identityref 要求 `module:identity` 限定（XML prefix 由 codec 先解析，§7.1），身份必须存在且对每个 base **严格派生**（base 本身不可作值，对齐 Y-06）；instance-id 经 `ParseInstanceID` 规范化 key/leaf-list 值。**严格词法**：除 string 外所有标量不接受前后空白（不做 TrimSpace）；decimal64 小数位数不得超过 fraction-digits（即使多余位为 0，如 `12.500` 对 fd=2 非法）；**binary 严格 base64**（RFC 4648 字母+填充、长度 4 的倍数、`=` 仅末两位、**显式拒绝 CR/LF 与所有空白**——Go `StdEncoding.DecodeString` 会忽略 `\r\n`，必须先做字符预检）；bits 仅单空格分隔且无首尾/重复空白；JSON number 仅普通十进制（拒指数记法，MVP 限制写入 §7.1）。
- **`ParseJSON`（RFC 7951 §6.1，第 4 轮修正 64-bit/decimal）**：`JSONNumber` **仅** int8/16/32、uint8/16/32；**int64、uint64、decimal64 只接受 `JSONString`**（`"123"` / `"12.50"`），收到 `JSONNumber` → `invalid-value`；`JSONBool` 仅 boolean；`JSONNull` 仅 empty；`JSONString` 还接受 string 类/identityref/enum/bits/binary/instance-id。解析后 `Value.Kind`：int8-32→KindInt（JSON number）、int64→KindInt64（JSON string）、uint8-32→KindUint、uint64→KindUint64、decimal64→KindDecimal（JSON string）；`Validate` 的 `jsonKindForValue` 按此映射，编码据此输出。**JSON 词法严格性**：`JSONNumber` 先验 RFC 8259 语法（拒 `+5`、`007`、`01`、`.5`、`1.`、`0x10`；`-0` 合法 token 但 uint 类型仍拒绝；指数 `1e2` 通过 JSON 语法检查但 YANG 数值解析不实现指数 → `invalid-value`，MVP 限制）；`JSONString` 的 int64/uint64 须为无 `+`/无前导零的规范整数字符串，decimal64 须为无 `+`/无前导零/无指数的十进制字符串。**嵌套 union**：`jsonCompatible` 对 `TypeUnion`（含嵌套）直接放行，由 `ParseJSON` 递归按成员类别选择（union{union{uint16,bool,empty},string} 的 number/bool/null/string 与 leafref→union 均有测试）；`Validate` 对 union 也逐成员调用 `ParseJSON`，行为一致。union 中 64-bit/decimal 成员只接受 JSONString。
- **`Validate(schema, t, v)`**：验证已规范化 `Value` 与类型/类别/约束/identity/leafref 目标类型/instance-id 一致；union 按 `v.Kind` 对应类别选成员。非规范值或 Kind 不匹配 → `invalid-value`；`KindLeafRef` 值对已编译 leafref 非法；anydata/anyxml 不走本函数。
- **`ParseInstanceID`**：解析规范 **module 名限定**路径（list 多 key 谓词任意顺序→按 schema key 顺序规范化、key/leaf-list 值经 `Parse` 规范化、路径节点必须在 schema 存在、list 必须带齐 keys、谓词仅允许在 list/leaf-list）。**RFC 7950 词法（第 4 轮修复）**：quoted-string 接受**单引号或双引号**（`\'`/`\"`/`\\` 转义；`Path.String()` 统一输出单引号）；位置谓词 `[N]`（正整数，无前导零）写入 `PathStep.Position`，**仅允许 ordered-by user leaf-list**（其它节点/列表/system 排序 leaf-list → `invalid-value`），与值/键谓词互斥；空叶/非法位置/混合谓词 `invalid-value`。XML prefix 由 codec 先经 `ResolveInstanceIDXML` 改写（§7.1）。
- **`ParseLeafRefPath`**：解析/规范化 prefix 已归一化为 module 名的 leafref 路径为 `LeafRefPath{Absolute, Steps}` AST（`LeafRefStep{Parent,QName,Preds}`、`LeafRefPred{Key,HasLiteral,Literal,Current}`）；`String()` 输出规范无空白串，`TargetQName()` 取末步 QName；**相对路径必须 `1*("../")` 开头且 `..` 只能出现在前导**（RFC 7950 path-arg；裸 `module:name` 相对路径拒绝）；谓词支持单/双引号字面量与 `current()/...`；精确语法与测试向量 §7.2。W1 用于 `Type.LeafRefPath` 规范化/静态解析，W2 用于 require-instance 求值（§6.5）。
- **`ParseDefault`（第 4 轮增加 prefix 映射）**：签名 `ParseDefault(schema, t, moduleName, prefixes, lexical)`；`prefixes` 是 W1 从模块/import 构建的 YANG prefix→module 映射（含自身 prefix）；先按原样 `Parse`（string/enum/已限定值），失败则把 `prefix:local` 按 prefixes 重写为 `module:local`（未知 prefix 失败），或无冒号时补 `moduleName:local`，再 `Parse`；union 同样适用，但 string 等能按原样成功的值不会被改写（`exsys:literal` 作为 string 保留）。测试覆盖 `ethernet`/`exsys:ethernet`/`if:eth`（导入前缀）/union/enum/string/未知名前缀/非法值。W1 必须传 prefix 映射；`registry.go`/README 措辞已改为 `ParseDefault`。
- **强制调用规则**：`internal/codec`（解码/编码/JSON 类别 + XML prefix 预处理）、`internal/datastore`（写后校验 + leafref 实例存在性之外的全部类型校验）、`internal/restconf`（URL 路径 list 键/leaf-list 值、fields/filter 比较值）、`internal/netconf`（subtree filter 内容匹配值、key 值）、`internal/yang`（default 规范化、leafref 路径规范化、类型元数据校验）**必须只调用 `internal/value`**；不得另写正则/范围/union 逻辑。RESTCONF URL 键（如 `.../interface[name=10]`）必须先 `value.Parse(schema, keyLeaf.Type, "10")` 得到规范 `Value` 再构造 `PathStep.Keys`，否则 `Node.Entry` 的 `==` 比较会因 Kind 不同失败（例如 `StringValue("10") != UintValue(10)`）。
- **边界**：leafref 的 `require-instance` 实例存在性求值（用 `ParseLeafRefPath` AST 查数据树、删除被引用实例时拒绝事务）由 `internal/datastore` 在整树校验中完成（同一事务视图）；`internal/value` 只解析目标类型与路径语法。**缺陷修复流程**：`internal/value` 由 W2 所有并唯一修复，W3/W4/W5/W1 不得复制/绕过；发现缺陷时在自身测试给出最小复现并交 W2，W2 优先修复（blocking，不排队），修复须带回归测试并同步本契约。
- 测试：`internal/value/value_test.go` 覆盖全部类型、严格 decimal/空白/base64(CR/LF)、union 成员选择（词法顺序与 JSON 类别）、**嵌套 union、leafref→union/uint/enum/bool Kind、RFC7951 int64/uint64/decimal JSON 字符串+JSON number 词法**、identityref 严格派生、instance-id 规范化/双引号/`[pos]`/非法路径、**LeafRefPath 语法向量（相对强制 `../`/绝对/谓词/current()/双引号/跨模块/转义/空白/非法）**、**ParseDefault prefix 映射**；`internal/codec/xmlprefix_test.go` 覆盖 prefix≠module 的 XML identityref/instance-id（含双引号/位置）；`internal/model` 覆盖 SubtreeFilter/ValueOps/Position/OrderedBy/Value JSON 类别；`internal/netconf` 覆盖 Capabilities；e2e R-09 覆盖 RFC 7951 类别与 leafref 往返。

---

## 6. Datastore 语义（契约）

### 6.1 三个 datastore 与生命周期

| 项 | running | candidate | startup |
|---|---|---|---|
| 初始内容 | 空树 | 空树（= running 的副本） | 空树 |
| 可写 | 是（`writable-running`） | 是 | 是 |
| `Edit/Replace` | 允许 | 允许 | 允许 |
| `Clear` | **拒绝** `operation-not-supported` | 内部：重置为当前 running 内容（**NETCONF `delete-config` 不接受 candidate → `operation-not-supported`**，§9.1） | 清空为空树（`delete-config` 唯一 MVP target） |
| `CopyConfig` 作为源 | 允许 | 允许 | 允许 |
| `CopyConfig` 作为目标 | 允许（原子替换） | 允许（原子替换） | 允许（原子替换） |
| `Commit` | 目标 | 源 | 无关 |
| `DiscardChanges` | 无关 | 重置为当前 running 内容 | 无关 |
| `Validate` | 允许 | 允许 | 允许 |
| 锁 | 允许 | 允许 | 允许 |

- `Commit`：取 candidate 快照 → 完整校验（同 §6.5）→ 锁检查（running 与 candidate 均不得被其他会话锁定）→ 原子发布为 running。成功后 candidate 内容与 running 相同（共享同一快照也可）；此后直接编辑 running **不会**自动同步到 candidate（再次 `DiscardChanges` 才同步）。失败时两方面均不变。
- 所有 datastore 仅内存；进程重启为空；无磁盘快照/日志。无初始数据导入功能（`startup` 不被自动加载到 running；如需可由运维 `copy-config startup -> running`）。
- 无用户 operational datastore；`Snapshot` 只返回配置数据。MVP 的 state 数据来自 `StateProvider` 合成树（yang-library/netconf-state，§9.4）：**NETCONF `<get>` = running 配置快照 ∪ StateProvider 状态**；`<get-config>` 严格只返回配置 datastore 内容（不含状态数据，状态路径查询返回空 `<data/>`）；RESTCONF `content=all`（默认）同上合并、`content=config` 仅配置、`content=nonconfig` 仅合成状态（`ietf-yang-library:yang-library`、`ietf-netconf-monitoring:netconf-state`）。任意其他 `config false` 模型数据（完整 operational）为 P1。

### 6.2 `Edit` 应用语义（`DataStore.Edit` 的确定性算法）

输入 `edits []model.Edit` 在**同一工作树**上按顺序应用；全部成功后整树校验；任一步失败则放弃全部。每一步：

1. **目标解析**：`edit.Path` 非空；逐 step 按 schema 解析（root 从 `Schema.DataIndex` 开始，list 步按 `Keys` 匹配/定位条目，`ChildIndex` 穿透 choice/case）。未知 QName → `unknown-element`；若 `QName.Module` 非空且该位置存在同名但不同模块的节点 → `unknown-namespace`；step 指向 list 但 `Keys` 数量/顺序与 `schema.Keys` 不符 → `missing-element`/`invalid-value`；step 指向 leaf-list 且 `Value` 为 nil 且 `Position==0` 视作整个 leaf-list；`PathStep.Position>0` 寻址 ordered-by user leaf-list 第 N 个值（与 `Value` 互斥，超出范围 → `data-missing`）。**所有 `PathStep.Keys`/`Value` 必须是 `internal/value.Parse` 产生的规范 Value**（datastore 不再重新规范化路径；Kind 不一致即 `invalid-value`）。缺失中间容器/列表（非 delete/remove）按需创建（merge/create/replace 均如此；**定义**：只有最终目标要求不存在；祖先容器可自动创建）。路径穿越 `config false` 节点做写操作 → `access-denied`。
2. **载荷检查（Def/Op 归属，确定）**：若 `Node != nil`，`Node.QName` 必须等于末 step 的 QName（否则 `bad-element`）；`Node.Kind` 必须与 schema 节点类型一致（容器↔NodeContainer，list↔NodeList 或 NodeListEntry（当目标为条目），leaf↔NodeLeaf，leaf-list↔NodeLeafList，any↔NodeAnyData/AnyXML；不符 `bad-element`）。载荷递归结构校验同规则；每个节点的 schema 必须存在且 `Config==true`（否则 `unknown-element`/`access-denied`）；节点 key 必须存在（见下）。**每个载荷节点（含 `Replace(tree)` 的整棵树）必须有非 nil 且与路径解析到的 schema 节点指针相同的 `Def`；`Def==nil` 或指向不符 → `bad-element`。datastore 不得信任/重绑错误 Def，也不得静默接受 nil Def；`Node.QName`/`Kind` 与 `Def` 不一致同样 `bad-element`。** **leaf-list 载荷的 `ValueOps`**：若 `Node.Kind==NodeLeafList` 且 `ValueOps != nil`，必须 `len(ValueOps)==len(Values)` 且每项是合法 `EditOp`，否则 `bad-element`；`ValueOps` 中元素 `OpNone` 表示继承节点有效 op；节点有效 op 为 `OpReplace` 时 `ValueOps` 必须全为 `OpNone`（逐值 replace 非法 → `bad-element`）。输入 edit 载荷与 `Replace` 的树视为**只读**：datastore 不得修改调用方树；写入新快照的节点副本统一 `Op=OpNone`、`ValueOps=nil`、`Def` 保持指针一致。codec 输出保证 Def 正确、载荷节点可带 Op/ValueOps。
3. **有效操作**：递归解析每个载荷节点的有效 op：`node.Op != OpNone` 用自身，否则继承父节点有效 op；根载荷继承 `edit.Op`，`edit.Op == OpNone` 视为 `OpMerge`。`edit.Op` 为 `OpDelete`/`OpRemove` 时按"删除目标节点/条目/leaf-list 值"处理（`Node` 必须为 nil 或忽略其内容）。合法组合：根 op ∈ {merge, replace, create, delete, remove}；继承到子节点的 op 同理。
4. **应用**（对工作树路径复制后的副本）：
   - **merge**：
     - container：目标不存在则创建；对每个载荷子节点递归 merge；未提及的子节点保留。
     - list（载荷为 NodeList 且路径指向 list 集合）：按 key 匹配现有条目；存在则递归 merge 该条目，不存在则新增条目；载荷重复 key → `data-exists`；载荷条目缺 key → `missing-element`。
     - list entry（路径带 keys 或载荷为 NodeListEntry）：先按路径 keys/载荷 key 确认条目；存在则递归 merge；不存在则创建条目（key 从载荷或路径补齐，冲突 `invalid-value`）。
     - leaf：设值（覆盖）。
     - leaf-list：**无逐值 op（`ValueOps` nil 或全 `OpNone`）**时，把载荷 `Values` 中尚不存在的值按顺序**追加**到现有值之后（RFC 6241 merge；值相等按规范词法比较），重复值只保留一次。**有逐值 op（`ValueOps` 第 4 轮新增）**：对每个值 i 取 `vop := Node.ValueOp(i, 节点有效op)` 并按值应用——`OpNone/OpMerge` 添加（不存在则追加，存在则保持）；`OpCreate` 必须不存在否则 `data-exists`，再追加；`OpDelete` 必须存在否则 `data-missing`，删除该值；`OpRemove` 存在则删、不存在 no-op；`OpReplace` 非法（`bad-element`）。同一载荷可对同一 leaf-list 的不同值分别 delete/create/remove/merge，均在同一工作树/事务内按顺序生效（例如先 delete 旧值再 create 新值）。节点有效 op 为 `OpDelete`/`OpRemove` 且带 `ValueOps` 时，每个值的 `vop` 覆盖继承 op（未标者沿用 delete/remove；逐值 `OpMerge` 出现则按 merge 添加）。
     - anydata/anyxml：整体替换 `Raw`/`RawFormat`。
   - **replace**：目标整棵子树替换为载荷（容器/list 条目/leaf-list 的全部值；未在载荷出现的子节点被删除）；目标不存在则创建；对于 list 集合：整个列表替换为载荷条目（`Node.Entries`）；路径指向 list 条目时只替换该条目（其余条目保留）；载荷 key 必须与路径 keys 一致（冲突 `invalid-value`）。
   - **create**：最终目标必须**不存在**（否则 `data-exists`）；创建载荷整棵子树（祖先可自动创建）；list 集合的每个载荷条目按 key 检查（任一已存在 → `data-exists`）；leaf-list 的每个值若已存在 → `data-exists`；缺 key → `missing-element`。
   - **delete**：最终目标必须存在（否则 `data-missing`）；删除容器/叶子/list 集合（所有条目）/指定 key 条目/leaf-list 指定值（`PathStep.Value`）或整个 leaf-list；删除叶子/条目不存在 → `data-missing`。
   - **remove**（**MVP 支持**，与 base:1.1 一致）：同 delete，但目标不存在/值不存在时静默成功（不报 `data-missing`）；成功仍触发整树校验。
   - 列表 key：路径已用 `Keys` 定位条目时，载荷缺 key leaf 则从路径填入；载荷中 key 值与路径不一致 → `invalid-value`（错误路径指向 key leaf）。
   - `config false` 节点的任何写操作（含 merge 创建）→ `access-denied`。
   - `default` 不写入存储；默认值只在编码阶段按 `with-defaults` 处理（P1）。
5. **整树校验**（§6.5；O(N)）通过后发布新快照（副本节点统一 `Op=OpNone`、`ValueOps=nil`，`Def` 为 schema 指针）；`opts.TestOnly` 为 true 时到此返回 nil 而不发布（也不发事件）。

原子性：多 `Edit` 要么全部生效要么一个都不生效；单条 edit 内部同。契约测试要求（W2 单测）：nil Def、错误 Def、QName/Kind 不符三年例均 `bad-element`；载荷带 Op 经写入后存储快照 `Op==OpNone`；调用方输入树未被修改。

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

- `Replace(ds, tree)`（Def/Op 归属确定，同 §6.2 第 2 步）：`tree` 为只读输入；逐节点校验 `Def` 非 nil 且与路径解析到的 schema 节点指针相同、QName/Kind 与 Def 一致，否则 `bad-element`（**不重绑、不兜底**）；输入树中的 `Op` 被忽略，发布副本统一 `Op=OpNone`；先整树校验（schema 结构/类型/约束/leafref 实例），失败不变；成功后发布。调用方树不被修改。
- `CopyConfig(src,dst)`：`src==dst` 为 no-op 成功；读取 src 快照，校验，检查 dst 锁，替换 dst；源树不可被修改（共享/克隆均可）。
- `Clear(ds)`：running → `operation-not-supported`；candidate → 发布 running 当前快照（等同 discard）；startup → 发布空树；检查目标锁；发布事件（若启用）。

### 6.5 校验（`DataStore.Validate` 与写后校验共用）

MVP 必须校验（错误标签见 §8 表）：
1. 结构：每节点在 schema 中合法（未知 → `unknown-element`/`unknown-namespace`）；Kind 匹配；list 条目 key 完整（缺失 `missing-element`）、key 类型合法且条目间唯一（重复 `data-exists`）；`Node.Op == OpNone`。
2. 值类型与约束：**全部委托 `internal/value.Validate(schema, def.Type, v)`**（禁止 datastore 自写类型逻辑）：内置类型词法/边界/符号/小数精度、`range`/`length`/`pattern`（用预编译 `Pattern.Re`，含 invert-match）/`enumeration`/`bits`（位置合法、不重复）/`binary` base64/`boolean`/`empty`/`decimal64`；`union` 按 Value.Kind 类别选成员；`identityref` 必须 module 限定、身份存在且对每个 base 严格派生（base 本身不可作值）；`instance-identifier` 语法/schema 路径/canonical（`value.ParseInstanceID`）。**leafref**：`value.Validate` 按 `Type.LeafRefTarget` 链解析目标类型校验值；`require-instance` 为 true 时，datastore 再用规范化 `LeafRefPath` 在同一事务视图求值目标实例必须存在（支持相对/绝对路径、list key 谓词、`current()` 基础形式；跨模块以 module 名解析；删除被引用实例导致悬空 → 事务拒绝并带 `error-path` 到悬空 leafref）。非法 → `invalid-value`（路径定位到该节点/key leaf）。
3. 节点存在性：`mandatory` 叶子/choice 必须存在，缺失 → `data-missing`；`presence` 容器语义（仅存在性影响，无默认填充）；list/leaf-list `min-elements` 不足 → `data-missing`，`max-elements` 超出 → `invalid-value`。
4. choice/case 互斥：同一 choice 下至多一个 case 有数据实例，冲突 → `invalid-value`（错误路径指向 choice 所属父节点/choice 路径），不论该节点是 merge 还是 replace 写入。
5. `unique`（P1 完整；MVP 对直接子 leaf 的 unique 元组实现）：重复 → `data-exists`。
6. `must`/`when`（**P1**）：MVP 不求值（不拒绝）；P1 按 XPath 子集求值，违反 → `operation-failed` + `error-app-tag`/`error-message`/`error-path`。
7. `config false`：存储树不得包含 `config false` 数据节点（写时已拒绝）。
8. 多约束错误：MVP 返回确定性第一个错误（遍历顺序：schema 声明顺序、key 顺序、值顺序）为 `*model.Error`；P1 可返回多个（协议层聚合）。

`Validate(ctx, ds)` 对当前快照执行 1–5（对已有树同样拒绝非法内容，例如通过 bug/测试注入）；不修改状态。

**LeafRef require-instance 求值规则（W2，`internal/datastore`；第 3 轮闭合，第 4 轮补 NodeList 透明层）**

- 对树中每个 `TypeLeafRef` 且 `RequireInstance==true` 的叶/叶列表值执行（`require-instance false` P1 仅做类型校验）；用 `value.ParseLeafRefPath` 解析 `Type.LeafRefPath` 得 AST（W1 已规范串，仍复用同一解析器，W2 不得另写 parser）。
- **逻辑层级与 NodeList 透明（第 4 轮明确）**：YANG 逻辑数据树是 container → list entry → leaf；`model.Node` 表示在 container 与 `NodeListEntry` 之间多了 `NodeList` 收集节点（`container.Children[listQ]` 是 `NodeList`，其 `Entries` 才是 `NodeListEntry`）。求值/`current()` 相对导航**必须把 `NodeList` 视为非逻辑层**：从 `NodeListEntry` 的 `..` 直接到父 container（跳过 `NodeList`）；从父 container 到 list 步经 `NodeList` 选/分支条目后逻辑上落在 `NodeListEntry`；`..` 永不停留在 `NodeList`。`NodeList` 本身没有对应 YANG 路径步（`Path`/schema 步对应 list schema 节点，数据树中解析到条目集合）。
- **起点**：绝对路径从 `Tree.Root`；相对路径从**当前 leafref 节点**（其逻辑父为 list entry 或 container；leaf 无子节点，`NodeName` 首步向下通常无结果）。按 AST 步骤遍历：前导 `..` 按逻辑层上移（leaf 的 `..`=entry；entry 的 `..`=父 container，跳过 NodeList）；`NodeName` 取当前 container/entry 的对应子节点；遇到 list 步时，若有谓词则只保留匹配所有谓词的条目，若无谓词则**分支处理所有条目**（例如 example-system `parent` 路径 `/exsys:system/exsys:interface/exsys:name` 的分支集合为全部 interface 条目；`sibling-name` 相对路径 `../exsys:name` 从 leaf 上移到同一 entry 再取 name）。`current()` 表达式从**原始 leafref 节点**按相同逻辑层规则导航（`..` 同样跳过 NodeList；`current()/../../x` 从 leaf→entry→父 container 的 x）。
- **谓词求值**：`Key='literal'`：用 key leaf schema 的 `Type` 调 `value.Parse` 规范化 literal，与条目 key leaf 的规范 `Value` 相等。`Key=current()/...`：从原始 leafref 节点按 `LeafRefExprStep` 导航（`..`/`NodeName`，无谓词）得到一个叶值（必须唯一/叶子；无值或多值 → 不匹配），用 key leaf 类型 `value.Parse` 规范化后比较（`current()` 结果通常已是规范 Value，直接字符串等值）。key 缺失/类型不符 → 该分支不匹配（不报错；schema 错误由 W1 加载期报）。
- **目标判定**：遍历结束收集目标节点集合（仅 leaf/leaf-list；终点必须是叶/叶列表，否则 schema 错误）。`require-instance true` 成立当且仅当：目标集合中存在 leaf 节点其规范 `Value == 当前 leafref 值`，或存在 leaf-list 节点其 `Values` 包含当前 leafref 值（当前值为 leaf-list 时，每个值都需满足）。目标集合为空或不含该值 → `invalid-value`，`error-path` = 当前 leafref 叶路径（`model.Path.String()`）；删除导致悬空的编辑在整树校验时同样被拒。
- 测试向量（W2 单测/e2e Y-07/X-02）：合法引用/悬空引用/跨模块/`current()` 谓词/list 无谓词分支/leafref 作为 key/删除被引用条目导致事务拒绝/`require-instance false`（P1）。

---

## 7. Codec 语义与 YANG 范围

### 7.1 编解码规则（MVP）

- **XML（RFC 7950）**：元素名=节点本地名；命名空间使用定义模块的 `namespace`；同一元素嵌套中模块变化时声明新 `xmlns`（允许在每元素上显式声明，保证正确优先于字节紧凑）；list 条目直接作为 `<list>` 的子元素（无 wrapper）；key 是条目普通子 leaf；choice/case 元素不出现；leaf-list 每个值一个元素；`empty` 为 `<leaf/>`；`identityref` 值 `prefix:identity`（prefix 由 codec 为模块选择并声明 `xmlns:prefix`；接受任意声明前缀）；`instance-identifier` 同样使用前缀并在每步带模块限定；anydata/anyxml 内容原样嵌入（受 `RawFormat` 限制，见 §13）；数字/布尔/decimal/bits/binary 按 YANG 规范词法。
- **JSON（RFC 7951）**：对象顶层成员必须用 `module:name` 限定；嵌套成员仅在与父模块不同（或顶层）时限定；list 为数组；list 条目为对象（key 作为字段）；leaf-list 为数组；`empty` 为 `[null]`；`identityref` 为 `"module:identity"`；`instance-identifier` 为 module 名限定字符串；anydata 为内嵌 JSON；**JSON number 仅 int8/16/32、uint8/16/32**（`Value.Kind.IsNumber()`：KindInt/KindUint）；**int64、uint64、decimal64 必须编码为 JSON string**（`"123"`、`"12.50"`；RFC 7951 §6.1；KindInt64/KindUint64/KindDecimal），收到 JSON number → `invalid-value`；boolean 为 JSON bool；字符串按 JSON 转义。**leafref 按 RFC 7951 §6.1 以目标类型编码**：解析器先 `EffectiveType` 得到目标 Type，`Value.Kind` 为目标类别；leafref→uint32/uint16 输出 JSON number（解码只收 number），leafref→int64/uint64/decimal64 输出 JSON string，leafref→bool 输出 bool，leafref→enum 输出 string。codec 不得把 leafref 当独立字符串类型编码，也不得按 schema TypeKind 自行决定 number/string。
- **标量委托与严格词法**：解码用 `value.Parse`（XML）/`value.ParseJSON`（JSON，按上述 JSON 类别）；编码直接使用 `Value.Kind` 决定 JSON 类别；codec 不重复任何 range/pattern/union/identity/leafref 解析。union 的 JSON 成员选择（含嵌套 union）、identityref 严格派生、leafref 目标类别均在 `internal/value`。**严格词法（第 3/4 轮修订）**：XML 元素文本原样传给 `value.Parse`，不做 trim——非 string 标量拒绝前后空白、制表/换行；**decimal64 小数位数 ≤ fraction-digits**（`12.500` 对 fd=2 非法，即使多余位为 0；`12.5`→规范 `12.50`、`12`→`12.00`）；**binary 严格 base64**（字母/填充合法、长度 4 的倍数、`=` 仅末两位、显式拒绝 CR/LF/空白——codec 不得把含换行文本透传给 Go base64）；bits 单空格分隔无首尾/重复空白；boolean 仅 `true`/`false`；enum/identityref/instance-id 原样（instance-id 接受单/双引号与 `[pos]`，canonical 单引号）。JSON：**number token 先验 RFC 8259 语法**（拒 `+5`、`007`、`01`、`.5`、`1.`、`0x10`；**指数记法如 `1e2` 在 MVP 解析为 `invalid-value`，记为 P1 扩展**）；int64/uint64/decimal64 的 JSON string 须规范数字字符串（无 `+`/前导零/空白/指数）；JSON string 不做 trim；`[null]` 仅 `empty`。codec 不得在传值前 `strings.TrimSpace` 或自行补零。
- **XML prefix→module（第 3 轮阻断项）**：XML 解码 identityref/instance-identifier 时，codec 必须构造当前元素作用域 prefix→namespace URI 表，并调用 `codec.ResolveIdentityRefXML` / `codec.ResolveInstanceIDXML` 将 `prefix:local` 改写为 `module:local` 后再 `value.Parse`（prefix≠module 的 example-system：`exsys:ethernet`→`example-system:ethernet`；`/exsys:system/...`→`/example-system:system/...`）；未绑定/未知命名空间 → `unknown-namespace`；JSON 值已是 module 名，不调用 helper。详见 §5.3。
- **解码严格性**：顶层未限定/未知模块、未知元素、元素形态不符、类型非法均返回 `*model.Error`（`malformed-message`/`unknown-element`/`unknown-namespace`/`bad-element`/`invalid-value`）。JSON 未知字段拒绝；重复 JSON 字段拒绝；XML 注释/PI 忽略；DTD/外部实体不解析（防 XXE）。解码后所有 `Value` 规范化；所有 `Node` 带 `Def`（指向路径解析到的 schema 节点指针）与 `Op`（仅载荷；默认 `OpNone`；`EditAttrs=true` 时写入 nc:operation）。
- **信封/包装**：`DecodeTree` + `Wrapper=true`：XML 根元素是 `<config>`/`<data>` 等信封，子元素为顶层数据节点；`Wrapper=false`：XML 根元素是单个顶层数据节点（RESTCONF 资源体），JSON 始终是对象（成员为顶层节点）。`EncodeTree`：JSON 为一个对象；XML 为顶层元素序列（无 XML 声明、无信封；NETCONF 自包 `<data>`/`<config>`；**RESTCONF `/restconf/data` 根 XML 必须自包单根 `<data xmlns="urn:ietf:params:xml:ns:yang:ietf-restconf">…</data>`**，空根为 `<data …/>`——见 §9.2）。`EncodeNode`：数据节点→根元素为其 QName；`Def.Kind==SchemaInput/SchemaOutput` → 根元素 `<input>`/`<output>`（JSON `"module:input"`/`"module:output"`），除非 `EncodeOptions.NoWrapper=true`（输出参数子元素序列/裸对象）；`SchemaNotification` → 根元素为通知 QName。`DecodeNode`：根元素/成员必须对应 `def`（RPC 输入可直接以 RPC 节点为 def，操作元素内为参数；RESTCONF 以 `Input` 为 def，根为 `<input>`/`"module:input"`）。
- **anydata/anyxml（MVP 提升）**：解析/schema/同一编码往返为 MVP：`Node.Raw` 保存原始片段与 `RawFormat`；XML 写 XML 读 XML、JSON 写 JSON 读 JSON 语义保持；跨编码（XML↔JSON）MVP 返回 `operation-not-supported`（P1 转换）。R-09 以每编码各自往返验收。
- **选项**：`Pretty` 缩进（JSON 2 空格、XML 2 空格）；`Content` 跳过 `config false`（`ContentConfig`）或仅 `config false`（`ContentNonConfig`）；`WithDefaults`：MVP 仅 `explicit`（不输出默认值）；其他值 P1，MVP 收到非空非 explicit 时返回 `operation-not-supported`。
- **错误文档**：`EncodeErrors`：JSON 为 `{"ietf-restconf:errors":{"error":[{...}]}}`；XML 为 `<errors xmlns="urn:ietf:params:xml:ns:yang:ietf-restconf"><error>...`；字段 `error-type`、`error-tag`、`error-app-tag`（若有）、`error-path`（若有）、`error-message`、`error-info`（每 key 一个子元素/成员，值字符串）。`errs` 为空返回空文档（`{"ietf-restconf:errors":{}}`/对应 XML）。
- **未支持格式**：未知 `Encoding` → `operation-not-supported`/`invalid-value`（协议层在分发前校验）。

### 7.2 YANG 编译范围

MVP（P0，必须）：
- **修订选择（单一算法，消除矛盾）**：候选按 `(name, revision)` 索引（内嵌 + `--models` 目录递归 `*.yang`）；目录同 key 覆盖内嵌；两个目录文件同 key → 报错列出两路径。**每个模块名只编译一个激活修订**；激活修订用不动点选择：初始取候选最新修订（日期字典序，`""` 最小）；若任一激活模块有显式 `import ... { revision-date R; }`，被导入模块激活修订改为 `R` 并重新扫描（有界迭代）；两个激活模块钉住同模块不同修订、或钉住不存在的 `(name,R)` → 报错列出 importer；无 `revision-date` 的 import 使用目标模块激活修订。未选中候选修订被忽略（非错误）；目录中较新修订覆盖内嵌较旧修订，除非被激活模块显式钉住。细则见 `models/README.md`。缺失依赖/循环 import/修订冲突 → 加载失败并报模块名与路径/行号。
- `module`、`yang-version`（1.0/1.1，规范化 `"1.0"`/`"1.1"`；1.0 拒绝 1.1 专属语句）、`namespace`、`prefix`、`revision`、`import`；`include`/子模块作用域 P1。
- `typedef`（作用域、类型链、限制收紧校验、继承 default/units、循环定义拒绝）；`grouping`/`uses`/`refine`（展开、嵌套 uses、refine 覆盖允许项、grouping 不成为数据节点）；`augment`（绝对 `/mod:node` 与相对路径；增补节点 QName.Module 为 augment 模块；目标不存在/类型不符在加载期报错；跨模块 augment 不依赖解析顺序）；`choice`/`case`（含 short-case，case 不出现在数据/路径/线格式；支持嵌套 choice）。
- 数据节点：`container`（presence）、`leaf`、`leaf-list`、`list`（`key`、`config false` 的 keyless list；`min/max-elements`/`unique` 元数据编译，unique 直接子 leaf 元组 MVP 执行，完整语义 P1）、**`anydata`/`anyxml`（MVP：解析/schema/同编码往返，无 key；见 §7.1）**。`rpc`（input/output）、顶层 `notification` 编译为 schema（MVP 可被 get-schema/yang-library 看到；RPC 调用/通知投递为 P1）。
- `identity`/`identityref`（模块内/跨模块 base、派生关系；default 值规范化见 §4.2）；`leafref`（**精确语法/向量见下方 LeafRefPath 契约**；编译期把 prefix 规范化为 module 名、用 `internal/value.ParseLeafRefPath` 解析并**设置 `Type.LeafRefTarget`**（静态路径解析：忽略谓词/current()，相对路径从 leafref 所在 schema 节点起算，目标必须是 leaf/leaf-list；无法解析 → 加载错误）；`require-instance` 默认 true；1.1 显式 false 为 P1）；`union`（嵌套 union/typedef/enum/identityref/leafref，按声明顺序匹配；JSON 类别规则见 §5.5）；`instance-identifier`；所有内置类型与限制：`string`、`int8/16/32/64`、`uint8/16/32/64`、`decimal64`（fraction-digits）、`boolean`、`empty`、`binary`、`bits`、`enumeration`、`union`、`identityref`、`leafref`、`instance-identifier`；`range`/`length`/`pattern`（**`Pattern.Re` 预编译**；`modifier invert-match` MVP 支持）、default/units（**default 规范词法见 §4.2，W1 调 `value.ParseDefault`**；leaf-list 多 default 存 `Defaults`）。
- `config true/false` 继承；`mandatory`、`presence`；`deviation`（P1）、`feature`/`if-feature`（MVP 解析并**全部启用**，把全部声明 feature 名升序写入 `Module.Features`，不裁剪 schema；P1 允许禁用/裁剪）、`when`/`must`（MVP 解析保存，不求值；P1 求值）、**`ordered-by` 编译到 `SchemaNode.OrderedBy`（缺省 system；保留插入/声明顺序，`insert`/`point` P2；纳入内嵌模型解析/保留清单）**、`min/max-elements` 执行，完整语义边界 P1。
- **内嵌模型的结构解析义务（MVP）**：`models/std` 与 `models/examples` 中出现的所有语句，MVP 解析器必须至少完成语法解析与结构编译/保留，不得因 P1 语句导致加载失败：`action`、`feature`/`if-feature`、`must`、`when`、`anydata`/`anyxml`、`leaf-list default`、`choice default`、`require-instance false`、`unique`、`ordered-by`、**相对与绝对 `augment`**、嵌套 `notification`、`extension` 声明（未知 extension 容忍）。相应 P1 运行时语义（feature 裁剪、must/when 求值、action 调用、嵌套通知订阅、deviation 合并）保持 P1。已提交的 `example-system` 含相对 augment（`augment interface`）与相对 leafref（`sibling-name`）；`example-augment` 含绝对跨模块 augment；P1 伴生模型加入前须同步本条。
- **未知 extension 容忍（P0）**：未知 extension 语句（带参数/子语句）必须成功解析并忽略，不得导致模型加载失败——这是加载 IETF/IANA 模型的前提。已知 extension 声明/保留 P1，annotation/元数据 P2。
- 子模块 `include`/`belongs-to`：P1（但 import 必须支持）；YIN：P2；schema mount：P2；完整 XPath：P2。
- 错误：加载/编译失败必须返回可定位错误（模块名、文件/行号或路径、原因），启动失败（CLI 退出 1，stderr）；不得静默忽略悬空 augment/leafref 路径（`LeafRefTarget` 解析失败为加载错误）。
- W1 验收单测：显式 revision-date 钉住、无钉选最新、冲突钉住报错、目录重复 key 报错、目录同 key 覆盖内嵌、未选中修订忽略；`LeafRefTarget`（含跨模块/typedef/union）；`Pattern.Re` 非 nil；`Module.Features` 升序全量；**example-system 默认值编译后 `Default` 为规范词法（`type` 的 `default ethernet` → `Default="example-system:ethernet"`, `HasDefault=true`；`mtu`/`enabled`/`admin-state` 规范）**；`Type.LeafRefPath` 规范串等于 `ParseLeafRefPath(...).String()`；example-system 加载。

**LeafRefPath 精确契约（W1 生成 ↔ W2 求值共用；第 3 轮闭合，第 4 轮对齐 RFC 7950 path-arg）**

- **存储**：`Type.LeafRefPath` 为**已把前缀归一化为 module 名**的规范字符串（由 `value.ParseLeafRefPath(s).String()` 产出）；`Type.LeafRefTarget` 为静态解析目标叶/叶列表 `*SchemaNode`；`RequireInstance` 默认 true。
- **规范语法**（`internal/value.ParseLeafRefPath` 实现；`NodeName = module-name ":" local-name`，**所有 QName 必须 module 名限定**；输入允许 `/`,`=`,`[`,`]` 附近空白，`String()` 去除）：

```
path          = absolutePath | relativePath
absolutePath  = "/" NodeName { "[" pred "]" } { "/" NodeName { "[" pred "]" } }
relativePath  = 1*("../") NodeName { "[" pred "]" } { "/" NodeName { "[" pred "]" } }
pred          = NodeName "=" ( quoted | currentExpr )
quoted        = "'" { char | "\" char } "'" | DQUOTE { char | "\" char } DQUOTE
currentExpr   = "current()" 1*( "/" ( ".." | NodeName ) )
```

  - **相对路径必须 `1*("../")` 开头**（RFC 7950 path-arg `relative-path = 1*("../") descendant-path`）；`..` 只允许出现在前导（绝对路径不可含 `..`，QName 之后不可再 `..`），否则加载错误。裸 `module:name` 相对路径非法。
  - 相对路径从**当前 leafref 所在节点**起算：前导 `..` 上移一层（leafref 叶子的 `..`=其父 list entry/container；逻辑层规则与 NodeList 跳过见 §6.5）；`NodeName` 向下选子节点。绝对路径从 datastore 根起算。
  - 谓词只允许用于 list 步（过滤条目）；同一 list 步可多个谓词；MVP 谓词 key 必须是对应 list 的 key leaf（W1 校验）。`current()` 表达式从**原始 leafref 节点**起算（`..`/NodeName 相对导航，1+ 步），MVP 表达式内不允许谓词（P2）；`current()` 只能出现在谓词 RHS。
  - 未加前缀的 YANG 源路径（如 `../name`）由 W1 按当前模块补全为 `../<module>:name`；跨模块前缀按 import 的 prefix→module 解析。`deref()`/函数/算术/其他 XPath 子句不支持（加载错误；P2）。
- **测试向量**（`value_test.go TestLeafRefPathSyntax` 已覆盖；相对/绝对/双引号/空白/转义）：
  1. `../exsys:name`（相对 sibling；example-system `sibling-name` 的 YANG 源 `../name` 规范化为此）
  2. `../exsys:interface[exsys:name=current()/../exsys:name]/exsys:mtu`
  3. `../../exsys:system/exsys:interface[exsys:name=current()/../exsys:name]/exsys:mtu`
  4. `/exsys:system/exsys:interface[exsys:name='eth0']/exsys:mtu`（绝对 + 字面量谓词）
  5. `/if:interfaces/if:interface[if:name=current()/../exsys:name]/if:enabled`（跨模块）
  6. `/exsys:system/exsys:interface[exsys:name='a\'b\\c']/exsys:mtu`（转义）
  7. `"/exsys:system / exsys:interface[ exsys:name = current() / .. / exsys:name ] / exsys:mtu"` → 规范无空白串
  8. `"/exsys:system/exsys:interface[exsys:name=\"eth0\"]/exsys:mtu"` → 规范单引号（双引号字面量）
  9. example-system 的 `parent`：`/exsys:system/exsys:interface/exsys:name`（**list 步无谓词**：目标为所有 interface 的 name 叶节点集合，require-instance 为"存在某条目的 name 等于 leafref 值"）；`sibling-name`：`../exsys:name`。
  10. 非法：空串、`/`、未限定 `name`、**裸相对 `exsys:name`**、`../a/../b`、`/a/../b`、顶层 `current()`、`[exsys:name]`、非引号非 current 的谓词值、未闭合引号、`current()` 无路径、extra 后缀。
- **W2 求值语义（require-instance，§6.5）**：见 §6.5 新增的 LeafRef 求值规则；AST 直接来自 `value.ParseLeafRefPath`，不得再自写字符串解析。

### 7.3 模型集合

- 内嵌 `models/std` 与 `models/examples`（`models.Builtin`）；`Registry.Load(dirs...)` 加载内嵌 + 目录（递归 `*.yang`；修订选择算法见 §7.2，唯一权威；`models/README.md` 同步）。
- 标准集（M4/G1；revision 依据 `docs/research/protocol-scope.md` §4.2）：**P0（含第 4 轮提升的 `ietf-datastores@2018-02-14`）**：`ietf-yang-types@2013-07-15`、`ietf-inet-types@2013-07-15`、**`ietf-datastores@2018-02-14`**、`ietf-interfaces@2018-02-20`、`iana-if-type@2023-01-26`、`ietf-netconf@2011-06-01`、`ietf-netconf-monitoring@2010-10-04`、`ietf-yang-library@2019-01-04`、`ietf-restconf@2017-01-26`；P1 集：`ietf-ip@2018-02-22`、`ietf-restconf-monitoring@2017-01-26`、`ietf-yang-patch@2017-02-22`、`ietf-yang-metadata@2016-08-05`、`ietf-netconf-with-defaults@2011-06-01`、`ietf-netconf-nmda@2019-01-07`、`ietf-origin@2018-02-14`、`notifications@2008-07-14`、`ietf-netconf-notifications@2012-02-06`、`ietf-subscribed-notifications@2019-09-09`（P2）。
  - **P0 import 闭包（第 4 轮闭合）**：`ietf-yang-library@2019-01-04` 导入 `ietf-yang-types`、`ietf-inet-types`、**`ietf-datastores`**（无 revision-date），其 datastore 列表使用 `ds:running`/`ds:candidate`/`ds:startup` 等 identity；缺 `ietf-datastores` 会导致 Y-01 加载失败、W6 无法组装 yang-library/netconf-state（N-18/R-11/X-05）。`iana-if-type` 派生自 `ietf-interfaces`；其余 P0 模型（interfaces/netconf/netconf-monitoring/restconf）的无 revision-date import 由 §7.2 固定点解析。**W7 必须从实际交付文本提取全部 import、核对传递闭包并写入 `models/manifest.json` 的 `deps`**（`models/std/README.md` 同步）。
- 示例（`models/examples`）：**已提交** `example-system@2026-12-25`（最小 P0、自包含无 import，含 typedef/grouping/uses/refine/container/presence/list-key/leaf/leaf-list/choice-case/identityref/enum/bits/bool/empty/decimal64/binary/union/绝对 leafref `parent` + 相对 leafref `sibling-name`、instance-id、**相对 augment** `augment interface { leaf description; }`、rpc、top-level notification、anydata；不含 P1 语义语句）+ **`example-augment@2026-12-25`**（import example-system、绝对跨模块 `augment "/exsys:system/exsys:interface"` 加 `qos-policy`，增补节点归 example-augment）；M4 增加 P1 伴生 `example-p1`（`action ping` → QName `example-p1:ping`、feature/must/when/nested notification）、`example-ext`、`example-deviations` 并升级 `example-system` 使用 inet/yang 类型，附 `models/manifest.json`（name/revision/namespace/source/sha256/deps）。
- 服务状态模型与字段归属（**不再留待 M4 决定**）：`api.StateProvider` 由 `internal/server.stateProvider` 实现（W6），从 schema 合成状态树（不写入 config datastore）：
  - `ietf-yang-library:yang-library`（MVP）：module-set-id、module-set/modules（name、revision、namespace、features、deviations、conformance-type）、schema/datastore 列表；字段来自 `Module` 元数据（W1/W7），W6 组装；W4 经 `<get>` 提供、W5 经 RESTCONF 提供；W8 校验两协议与 `get-schema` 一致。`modules-state`（RFC 7895 兼容）如 schema 存在则 P1。
  - `ietf-netconf-monitoring:netconf-state`（MVP 子集）：`capabilities`、`schemas`（identifier、version、format "yang"、namespace）；字段规范由 W4 按 RFC 6022 定义，W7 提供模型，W6 组装；**capabilities 必须来自 `netconf.Capabilities(schema)`（与 hello 同一实现，§9.1）**；`sessions`/`statistics`/`datastores` 动态字段 P1。
  - `ietf-yang-library:yang-library` 的 `datastore` 列表使用 `ietf-datastores` identity（`ds:running`/`ds:candidate`/`ds:startup`）；W7 的 std 模型必须包含 `ietf-datastores@2018-02-14`。
  - `ietf-restconf-monitoring:restconf-state`（P1，W5 提供字段）。
  - 实现契约：W6 的 `State()` 返回上述合成树；W4/W5 只读使用，不另造状态数据；`content=nonconfig` 返回该树，`content=all`/`get` 与配置合并（§6.1/§9.1/§9.2）。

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
- **Error.Path 统一渲染（闭合）**：内部、NETCONF `error-path` 与 RESTCONF `error-path` 全部使用 `model.Path.String()` 的规范形式 `/module:node[module:key='value']/module:leaf`（每步/每 key 带 module 名；单引号值内 `\`→`\\`、`'`→`\'` 转义；leaf-list 为 `[.='value']`）。**不做 XML prefix 转换、不按协议改写**；NETCONF 与 RESTCONF 对同一数据错误输出一致路径。错误路径由 `model.Path` 生成并赋给 `Error.Path`（`WithPath`），协议层原样输出（XML 文本转义除外）。
- 多错误（P1）：协议层可收集 `[]*model.Error`；MVP 每请求返回第一个错误（`DataStore`/`Codec` 确定性返回）。

### 8.2 错误标签映射（datastore/codec 必须遵守）

| 场景 | error-type | error-tag |
|---|---|---|
| XML/JSON 语法错误、信封错误、缺少/非法 message-id、错误分帧、重复 JSON 字段、filter XML 未绑定 prefix/非良构 | protocol | `malformed-message` |
| 未知模块命名空间/模块不匹配（数据载荷） | application | `unknown-namespace` |
| **subtree filter 元素属于未加载命名空间/schema 不存在** | — | **不报错；该 filter 节点不匹配任何数据**（§9.1；不得返回 unknown-element/unknown-namespace） |
| filter 属性 `select`/非法 `type`；filter 元素同时有文本和子元素 | application | `invalid-value` |
| filter `type="xpath"` | protocol | `operation-not-supported` |
| 未知节点/叶子/元素（schema 不存在） | application | `unknown-element` |
| 节点形态/Kind 与 schema 不符、载荷 QName 与目标不符、`Def` 为 nil/指针不符、未知 XML 属性；`nc:operation` 属性值非法（`EditAttrs=true`） | application | `bad-element` / `unknown-attribute` / `bad-attribute`（见 §7.1） |
| `nc:operation="remove"`（MVP 已支持，缺失目标不报错） | — | 不产生错误；目标存在则删除 |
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
| `unlock` 非持有者/未锁；不支持的操作/能力/datastore；`delete-config` 目标为 running 或 candidate（MVP 仅 startup）；`test-option=set`；`format=yin` 未支持；RPC 未注册 | protocol | `operation-not-supported` |
| 入站消息/请求体超过上限；NETCONF 出站响应超过 8 MiB（改发 rpc-error） | protocol | `too-big` |
| RESTCONF 出站响应超过 8 MiB（见 §3.4） | application | `operation-failed`（HTTP 500） |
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

NETCONF 错误：`<rpc-reply message-id="..."><rpc-error><error-type>...</error-type><error-tag>...</error-tag><error-severity>error</error-severity>...<error-path>...</error-path><error-message xml:lang="en">...</error-message><error-info>...</error-info></rpc-error></rpc-reply>`；`error-info` 含 `<session-id>`（lock-denied）等；成功无数据操作用 `<ok/>`。`error-path` 内容为 §8.1 的规范 module 名限定路径（XML 转义后输出）。

---

## 9. 协议范围：MVP / P1 / P2

### 9.1 NETCONF over SSH（服务端）

- **传输（MVP）**：`golang.org/x/crypto/ssh` 服务端；**SSH 通道**：必须接受 channel request `subsystem` 且子系统名为 `netconf`（RFC 6242 §4.1，主路径）；为运维兼容另接受 `shell` 与 `exec`（命令 `netconf` 或空字符串）。认证**仅** `password`（使用 `Services.Auth`；`netconf.Config` 不含凭据）；主机密钥：`netconf.Config.HostKey`（PEM 解析，CLI `--host-key`）或空时启动生成临时 Ed25519 密钥；不提供 `none`/公钥认证（公钥 P2）；SSH 算法用 x/crypto 默认安全集（curve25519/ed25519、aes-gcm/chacha20-poly1305、hmac-sha2 等），禁用 legacy。**默认常量（`internal/netconf/server.go`，W4 必须照此实现并测试）**：`DefaultHelloTimeout=10s`、`DefaultIdleTimeout=5m`、`DefaultWriteTimeout=30s`、`DefaultMaxMessageBytes=8 MiB`、`DefaultMaxSessions=256`；会话超限在 hello 前直接关闭连接；入站消息超限回 `too-big`（若可解析 message-id）并关闭会话；出站响应超限改回 `too-big` 并保持会话。
- **分帧（MVP）**：hello 始终用 EOM `]]>]]>`；双方 hello 后，若 client 声明 `base:1.1` 则用 RFC 6242 chunked（`\n#<len>\n<data>\n##\n`，多 chunk、零 chunk、长度校验），否则 EOM。server hello 同时声明 `base:1.0` 与 `base:1.1`。message-id 原样回传（XML 转义）；会话内串行处理；缺失 message-id → `malformed-message`；重复不特别拒绝（按序处理）。**与 loadgen 互认（W4/W8 契约测试）**：loadgen 以 `subsystem netconf` 建通道、读 server hello、client hello 同时声明 `base:1.0`+`base:1.1`（因此使用 chunked）、使用 `ssh.InsecureIgnoreHostKey()` 接受临时主机密钥；W4 单测/e2e N-01/N-02 必须覆盖 subsystem netconf、EOM 与 chunked 两种分帧。
- **能力（MVP 声明；单一来源 `internal/netconf/capabilities.go`）**：固定顺序 `netconf.BaseCapabilities()` = `CapBase10` (`urn:ietf:params:netconf:base:1.0`)、`CapBase11` (`...:base:1.1`)、`CapWritableRunning`、`CapCandidate`、`CapValidate` (`validate:1.1`)、`CapStartup`、`CapRollbackOnError`；随后 `netconf.Capabilities(schema)` 为每个已加载模块按模块名排序追加 `ModuleCapability(m)` = `<namespace>?module=<name>[&revision=<rev>][&features=<f1,f2>][&deviations=<d1,d2>]`（RFC 6241 §5.1；features 来自 `Module.Features` 升序、deviations 排序、逗号分隔、无 revision 则省略 revision）。**hello（W4）与 netconf-state/capabilities（W6）必须调用同一函数，不得各自拼接**（N-18/R-11/X-05 一致性）。**不声明** `xpath`、`url`、`confirmed-commit`、`writable-startup`（`startup` 能力已覆盖）、`notification`（P1 加入）、`with-defaults`（P1 加入）、`interleave`（P2）。`get-schema` 由 `ietf-netconf-monitoring` 模块能力体现。
- **操作**：
  - `<hello>`（双向，MVP）；`<rpc>` 通用包装（MVP 仅内置操作分发；YANG RPC 调用 **P1**，未注册 → `operation-not-supported`）。
  - **`<filter>`（subtree；第 4 轮阻塞修复，W4 自解析）**：`<filter type="subtree">` 的 XML 由 `netconf.ParseSubtreeFilter`（`internal/netconf/filter.go`，W4 所有）解析为 `model.SubtreeFilter`（§4.4），**不经 `api.Codec.DecodeTree/DecodeNode`**；`type` 缺省=subtree；`type="xpath"` → `operation-not-supported`；`select` 等未知属性/同时有内容与子元素 → `invalid-value`；filter 元素命名空间由作用域 xmlns 解析，**schema 未知的节点或未加载命名空间只“不匹配”，绝不报 unknown-element/unknown-namespace**（未绑定 XML prefix 属 malformed XML → `malformed-message`）。语义：空叶 selection = presence match（匹配任意存在值，数值叶无需值）；文本 content-match 的叶子值按数据节点 schema 类型经 `internal/value.Parse` 规范化比较（filter 文本无法解析/类型不符 → 不匹配，不报错）；containment 递归匹配；list 条目的 key 谓词按内容匹配过滤条目；空 `<filter/>` 根（无子元素）= 全部数据；不匹配 → 空 `<data/>`。W4 单测/e2e N-03 必须覆盖：容器/列表 key/空叶（string 与数值叶）/内容匹配/未知节点不匹配/xpath 拒绝/select 拒绝。
  - `<get>`（MVP）：**返回 running 配置快照与 `StateProvider.State()` 的合并只读视图**（config + 合成 state；无用户 operational 数据）；使用上面的 subtree filter 规则（含状态数据过滤）；xpath filter 不支持（`operation-not-supported`，未声明 capability）。响应超 8 MiB → rpc-error `too-big`（提示 filter）。
  - `<get-config>`（MVP）：`<source>` running/candidate/startup；**只返回 config 数据**（不含 StateProvider 状态；查询状态路径返回空 `<data/>`）；使用同一 subtree filter 规则；`<data>`。
  - `<edit-config>`（MVP）——**nc:operation/default-operation 归属闭合**：
    1. netconf 用 `codec.DecodeTree(configBytes, XML, api.DecodeOptions{Wrapper:true, EditAttrs:true})` 解码 `<config>`：`nc:operation`（base:1.0/1.1：merge/replace/create/delete/remove）写入 `Node.Op`；无属性 → `OpNone`；非法值/未知属性报错（§8.2）。**重复同名 leaf-list 元素按文档顺序聚合成一个 `NodeLeafList` 的 `Values` + 平行 `ValueOps`**（每元素 op；§5.3），不合并丢失逐值操作。
    2. netconf 调 `netconf.EditsFromTree(schema, tree, defaultOp)`（`DefaultMerge`/`DefaultReplace`/`DefaultNone`，与 `model.EditOp` 分离的 `netconf.DefaultOperation`）生成 `[]model.Edit`：
       - merge/replace：每个顶层载荷节点生成一条 `Edit{Path: 该节点路径, Op: OpMerge/OpReplace, Node: 载荷子树}`（leaf-list 节点原样携带 `ValueOps`）；嵌套显式 `Node.Op` 由 datastore 继承规则处理；未标 op 的节点继承 root op。
       - **none**：有效 op = 自身 `Node.Op`（显式）否则父有效 op，否则"无操作"；仅对有效 op 非空的节点生成**路径寻址** `Edit`（路径穿过未标注祖先并携带 list 条目 key；list key 取自条目载荷，缺失/非法 → `missing-element`/`invalid-value`）；未标注且无显式祖先的节点跳过——**例外：leaf-list 节点自身 `Node.Op==OpNone` 但任一 `ValueOps[i]` 为显式 op 时，在 leaf-list 路径发出 `Edit{Op: OpMerge, Node: 该 leaf-list 节点}` 让逐值操作生效**；显式 op 节点的整棵子树继承该 op（除非嵌套覆盖）。因此不需要 `model.EditOp` 的 "noop"，codec 也不接收 default-operation。
    3. 交给 `DataStore.Edit`（原子校验/应用/锁检查）；成功回 `<ok/>`。
    - `test-option`：**MVP 支持 `test-then-set`（默认）与 `test-only`**（后者用 `EditOptions.TestOnly` 校验但不发布）；**`set`（RFC 6241 §7.5.2 "不校验直接设置"）在 MVP 明确不支持 → 返回 `operation-not-supported`**（datastore 写路径恒校验，不提供绕过；RFC 允许不支持该可选模式；P1 若实现需单独设计无校验路径，不在 MVP）。`error-option` stop-on-error(默认)/rollback-on-error（MVP，原子语义下等价；失败返回原错误）/continue-on-error（**P1**，§9.4 N-05）；**`remove` 为 MVP 支持**（`OpRemove`，目标不存在静默成功；不是拒绝项；W4 单测覆盖 remove 命中/缺失与 `EditsFromTree` none 路径拆分）。
  - `<copy-config>`（MVP）：source = `<config>`(内联配置) / running / candidate / startup；target = running/candidate/startup；target=running 允许；原子替换；锁检查；`<url>` P2（不得实现本地文件读取，除非明确白名单）。
  - `<delete-config>`（MVP）：**只支持 target startup**（清空 startup，`Clear(Startup)`）；**running 与 candidate 均 → `operation-not-supported`**（RFC 6241 §7.7 仅要求 startup 支持；candidate 语义不明确，MVP 不做 `Clear(Candidate)` 的协议映射，仅 DataStore 内部保留"重置为 running"）。W4/e2e N-07 按此断言（删除 candidate 应报错而非静默重置）。
  - `<lock>`/`<unlock>`（MVP）：`<target>` 之一；错误映射 §6.3/§8。
  - `<validate>`（MVP）：`<source>` running/candidate/startup；调用 `DataStore.Validate`；成功 `<ok/>`。
  - `<commit>`（MVP）：candidate → running；原子、校验、锁检查；`confirmed`/`confirm-timeout`/`persist`/`persist-id` 与 `<cancel-commit>` 为 P1（MVP 收到 `confirmed` → `operation-not-supported`）。
  - `<discard-changes>`（MVP）：candidate := running；成功 `<ok/>`。
  - `<close-session>`（MVP）：优雅结束，释放锁/订阅，回 `<ok/>` 后关连接。
  - `<kill-session>`（MVP）：`<session-id>`；**不存在/非数字/自身 → `invalid-value`（确定值）**；目标会话被强制断开并释放锁；发起方 `<ok/>`。
  - `<get-schema>`（MVP）：`identifier`（必填）、`version`（可选；缺省=已加载修订）、`format`（缺省 `yang`；`yang` 返回 `Module.Source` 文本；`yin` → `operation-not-supported`；其他值 → `invalid-value`）；未知模块/版本 → `data-missing`；返回 `<data>` 文本（RFC 6022 格式）。
  - **P1**：`<rpc>` YANG RPC 分发（经 `Services.RPC`；`RPCRegistry` + 内置示例处理器，§5.1）、action、`<create-subscription>`/`<notification>`（RFC 5277；NETCONF stream；`eventTime`；`interleave` P2）、`confirmed-commit`/`cancel-commit`、NMDA `get-data`/`edit-data`（RFC 8526）、`with-defaults`（RFC 6243）、NACM/ACL（P2）。RESTCONF 与 NETCONF 共享同一 `Notifier`/事件模型与流注册（P1）。
  - **P2**：`url`、xpath filter、TLS（RFC 7589）、call-home（RFC 8071）、RFC 8639/8650 动态订阅、YANG Push（RFC 8641）、schema mount。

### 9.2 RESTCONF（服务端）

- 基础路径 `/restconf`（`Config.BasePath`，空则默认）；`GET /.well-known/host-meta`（RFC 6415，返回指向 `/restconf` 的 Link；MVP 不要求认证）；`GET /restconf`（restconf-state）为 P1。
- **XML 根信封（闭合）**：`GET /restconf/data`（datastore 根资源）的 XML 响应必须是**单个根元素** `<data xmlns="urn:ietf:params:xml:ns:yang:ietf-restconf">…顶层元素…</data>`；空根为 `<data xmlns="urn:ietf:params:xml:ns:yang:ietf-restconf"/>`。JSON 根为对象（成员为顶层节点）。单资源 GET 由 `EncodeNode` 产生各自根元素（如 `<system xmlns="urn:example:yang:example-system">`）。`EncodeTree` 的 XML 片段只用于协议层信封内部，不得直接写出多根 XML。e2e R-01/R-02 必须有 XML 根元素断言。
- **端点**：
  - `/restconf/data/{path}`：MVP CRUD（GET/POST/PUT/PATCH merge/DELETE）；`/restconf/data` 根 GET（`content=all` 默认：所有顶层配置+状态数据；`content=config` 仅配置）。路径语法：顶层节点 `module:name`（必填模块名）；list：`list=key` 或多 key `list=k1/k2`（URL 编码，按 schema key 顺序）；leaf-list：`leaf-list=value`；嵌套容器/list 条目；非法编码/语法 → 400 `malformed-message`/`invalid-value`；合法但不存在 → 404 `data-missing`。**URL 中的 list key/leaf-list 值必须经 `value.Parse(schema, keyLeaf.Type, decoded)` 得到规范 `Value` 再构造 `Path`**（使 `Node.Entry`/`==` 匹配正确，例如 `[name=10]` 仅对实际数值类型 key 合法）；解析失败 → 400 `invalid-value`。
  - `/restconf/operations`：MVP GET 返回已定义 RPC 的目录（`ietf-restconf:operations` 结构，由 schema 派生）；`/restconf/operations/{module}:{rpc}` POST 调用 **P1**（经 `Services.RPC`）；action `/restconf/data/.../{action}` **P1**。
  - 数据 `ietf-yang-library:yang-library`、`ietf-netconf-monitoring:netconf-state`（MVP 合成状态，来源 `StateProvider`，路径与字段见 §7.3/§9.4）；`ietf-restconf-monitoring:restconf-state`（P1）。
  - `/restconf/streams`、`/restconf/streams/{stream}` + `Accept: text/event-stream` **P1**（SSE/RFC 8040 通知；RFC 8639/8650 P2）。
  - `/restconf/yang-library-version`、schema 下载（`application/yang`）P2；HEAD/OPTIONS P1；ETag/If-Match P2。
- **资源表示形态（第 4 轮固定；RFC 8040 §4.3/§4.4/§4.5/§4.6）**：
  - JSON：list 集合与 leaf-list 集合为数组（可空 `[]`）；**单个 list 条目资源为数组含一个对象**（`{"module:list":[ {...} ]}`）；单个 leaf-list 值资源为数组含一个标量（`{"module:leaf-list":["v"]}`）；容器为对象、叶子为标量；datastore 根为对象。
  - XML：datastore 根响应/请求为单根 `<data xmlns="urn:ietf:params:xml:ns:yang:ietf-restconf">…</data>`；容器/list 条目/叶子/单个 leaf-list 值为单根元素（list 条目 `<list xmlns="ns">…</list>`，key 为子 leaf；单值 `<leaf-list xmlns="ns">v</leaf-list>`）。**list 集合或 leaf-list 集合（URL 无 key/value 谓词）**：条目数 **>1 → 400 `invalid-value`**（RFC 8040 §4.3：XML 不得返回多个顶层元素）；**==1 → 200 单根元素**；**==0 → 404 `data-missing`**（JSON 侧集合为空数组时 200 `[]`，存在空集合节点才算存在，节点缺失 404）。`EncodeTree` 的 XML 片段仅用于 `<data>` 信封内部。
  - POST create（RFC 8040 §4.4.1，body 恰好一个子资源实例）：list 条目 JSON `{"module:list":[ {…} ]}` / XML 单根 `<list>…</list>`；leaf-list 值 JSON `{"module:leaf-list":["v"]}` / XML `<leaf-list>v</leaf-list>`；容器 JSON `{"module:container":{…}}` / XML 单根 `<container>…</container>`；POST `/restconf/data` 顶层同理（JSON 顶层 module 限定对象 / XML 单根元素）。body 含多条/空数组 → 400 `invalid-value`；已存在 → **409 `resource-denied`（RFC 8040 §4.4.1；修正此前误写的 data-exists）**；成功 201 + `Location`（percent-encoded 子资源 URL）。POST 列表条目 key 来自 body/key 字段；非 list 容器子资源同规则。
  - PUT（RFC 8040 §4.5，body 为目标资源表示）：list 条目 JSON 数组恰一对象 / XML 单根条目；容器 JSON 对象 / XML 单根；leaf 标量对象；**leaf-list 集合** JSON 数组（整组替换）/ XML 仅 0 或 1 值（>1 无法表示为单根 → 400 `invalid-value`）；**list 集合** JSON 数组（整组替换）/ XML 仅 0 或 1 条目；datastore 根 JSON 对象 / XML `<data xmlns="ietf-restconf">` 信封（RFC 8040 B.2.4）。URL keys 与 body keys 不一致 → 400 `invalid-value`；新建 201、替换 204；目标被锁 → 409 `lock-denied`。
  - PATCH（`application/yang-data+json/xml`，plain merge，RFC 8040 §4.6.1）：目标必须存在（否则 404 `data-missing`）；body 为**目标资源表示**（容器对象 / list 条目 JSON 单元素数组或 XML 单根 / leaf 标量 / 根 JSON 对象或 XML `<data>` 信封；集合 XML 多元素 → 400）；JSON 数组按 key 合并条目（不删除未提及子项；不可删除）；成功 204（原子，失败不变）。`application/yang-patch+json/xml`（RFC 8072）**P1**。
  - DELETE：删除目标（叶子/容器/列表条目/leaf-list 值/键指定条目）；成功 204；不存在 404 `data-missing`。
  - 成功状态码：GET 200 + body；POST 201 + `Location`；PUT 201/204；PATCH 204；DELETE 204。`Content-Type` 响应 `application/yang-data+json` 或 `+xml`（按 `Accept`；无 `Accept` 默认 JSON）。
- **GET 的 content 语义与状态码（第 4 轮固定，消除空 200/404 歧义）**：
  - 视图：`full = running 配置快照 ∪ StateProvider.State()`（互不相交路径）。`content=all`（默认）用 full；`content=config` 过滤 `config true`；`content=nonconfig` 过滤 `config false`。
  - 解析目标：`/restconf/data` 根**总存在** → 200（按 content 过滤；空时 JSON `{}` / XML `<data xmlns="ietf-restconf"/>`）；其他路径在 full 中解析 schema+节点：路径未知/节点在 full 中不存在 → **404 `data-missing`**。
  - 应用 content 过滤：目标节点自身 `Config` 符合过滤 → 存在（容器/list 即使无子项也返回 200；叶子/leaf-list 返回值）；目标自身不符合但（容器/list 条目）有符合过滤的后代 → 保留为**结构 wrapper**，仅输出符合过滤的后代（例：config 容器内的 state 叶子在 `content=nonconfig` 下返回该容器 wrapper+state 叶子）；过滤后无任何保留节点 → **404 `data-missing`**（例：`content=config` 请求仅状态路径 yang-library → 404；`content=nonconfig` 请求纯配置路径 `example-system:system`（其下无 state 后代）→ 404）。list 集合：节点 Config 符合过滤且 0 条目 → JSON 200 `[]`、XML 404（见表示形态）；>0 条目按 XML 规则。
  - 查询参数：`depth=N`（MVP：1=仅直接子节点；非法 400）；`fields=...`（MVP 基本投影子集：`node1,node2(...)`，保留 list key 与必要节点；非法 400）；`filter=...`（MVP 基本 XPath 子集：绝对路径、谓词 `=`/`!=`、`and/or/not/contains`；无法解析 400；完整 XPath P2）；`with-defaults`（P1）；`pretty-print`（P2）。输出经只读视图 + `AppendNode/AppendTree` 编码（§3.6）；XML 集合多元素按 400 规则。
  - W5 单测/e2e R-02/R-11 必须覆盖：content=config/all/nonconfig 在 config-only/state-only/混合路径、根、空 list 的上述状态码与 body；R-03 断言 POST 重复 409 `resource-denied`；R-04/R-09 断言 list 条目 JSON 单元素数组与 XML 单根。
- **媒体类型与协商**：请求 `Content-Type` 必须是 `application/yang-data+json` 或 `application/yang-data+xml`（RFC 8072 的 `application/yang-patch+*` 为 P1）；否则 415。`Accept` 需包含可提供的类型（支持 `*/*`、`application/*`、q 值简单处理；无 `Accept` 默认 JSON）；无法满足 406。错误体编码与 `Accept` 一致。字符集 UTF-8；URL percent-decoding。
- **认证**：`Services.Auth != nil` 时所有 `/restconf/**` 要求 HTTP Basic（MVP 单管理员）；失败/缺失 401（`WWW-Authenticate: Basic realm="lighty"`）；`/.well-known/host-meta` 豁免；`Services.Auth == nil`（`DisableAuth`）不认证（仅嵌入/测试；CLI 始终启用）。凭据唯一来源 §2.3。
- **错误**：§8.2/§8.3；RFC 8040 标准错误标签；未知方法 405；请求体超限 413；响应超限 500 `operation-failed`（§3.4）；`error-path` 统一 §8.1。
- **RESTCONF 写路径与锁**：使用 `SessionID("restconf")`，锁冲突 409 `lock-denied`；POST/PUT/PATCH 校验由 datastore 统一完成；响应仅在所有 edit 原子成功后返回；body 解码 `EditAttrs=false`（`nc:operation` 属性在 RESTCONF 为未知属性错误）。
- **PATCH/YANG Patch/SSE**：P1（§9.4 R-06/R-13）。
- **anydata/anyxml**：同编码往返 MVP；跨编码 P1（§7.1）。

### 9.3 RPC 与通知（P1 预留，不改变 MVP 契约）

- RPC：`api.RPCService`（`server.RPCRegistry` 已实现；内置 example-system 处理器 §5.1）；NETCONF `<rpc>` 按 QName 查 `Schema.RPC`/`Schema.Actions` 后调用；RESTCONF `/operations/{rpc}` 与 action 调用；输入/输出编解码约定见 §5.3；未注册 → `operation-not-supported`；参数校验由 codec（类型/必填）+ 注册处理器负责。CLI `serve` 默认注册内置示例处理器（`example-system:reset-interface`；P1 伴生模型提供 `example-p1:ping` action）；e2e 黑盒调用这些处理器；自定义处理器经 `server.Config.RPC`。
- 通知：`api.Notifier`/`Subscription` + `model.Event`（`EventBus` 已实现+单测）；数据变更事件由 datastore 发布（写入成功后的 running/candidate 变化）；NETCONF `create-subscription`（NETCONF stream，P1）与 RESTCONF SSE `/restconf/streams`（P1）复用同一事件总线与过滤语义（subtree filter 由协议层实现）；慢客户端丢弃（可加计数）；P1 再细化事件粒度/过滤/重放（RFC 5277 replay、RFC 8639/8650 P2）。触发入口：`api.Notifier.Publish`（内置 `reset-interface` 已发布 `interface-state-change`）。

### 9.4 MVP 验收门禁表（与 `docs/research/protocol-scope.md` §5.1 逐条对齐）

> 研究文档的 P0 不是本项目 MVP 承诺；下表为**唯一验收口径**，`e2e/README.md` 同步。凡标 P1 的用例不得作为 MVP 合并门禁；标 N/A 的用例不进任何 e2e 门禁。

| ID | MVP 门禁 | 子范围 / 说明 | W |
|---|---|---|---|
| Y-01 | MVP | P0 模型集 + 最小 example-system 加载；module-set-id 稳定 | W1/W7 |
| Y-02 | MVP | 缺依赖/修订冲突/语法/悬空 augment·leafref 报错可定位 | W1 |
| Y-03 | MVP | grouping/uses/refine 展开，grouping 不可寻址 | W1/W2/W3 |
| Y-04 | MVP | **相对 augment**（example-system `augment interface`）+ **绝对跨模块 augment**（example-augment `/exsys:system/exsys:interface`）；增补节点 QName 属 augment 模块；相对/绝对 fixture 已提交 | W1/W7 |
| Y-05 | MVP | choice/case 互斥、case 不入线格式 | W1/W2/W3 |
| Y-06 | MVP | identity/identityref，严格派生（base 不可作值），JSON/XML 往返 | W1/W2(value)/W3 |
| Y-07 | MVP | leafref 目标类型/悬空拒绝/删除联动；**绝对（parent，无谓词 list 分支）与相对（sibling-name `../name`）fixture**；NodeList 透明层规则；`require-instance false` P1 | W1/W2/W3 |
| Y-08 | MVP | union 词法顺序 + JSON 类别成员选择 | W2(value)/W3 |
| Y-09 | MVP | typedef 限制链/默认/units/循环拒绝 | W1 |
| Y-10 | MVP | 全部内置类型与 range/length/pattern/enum/bits/decimal 边界 | W2(value) |
| Y-11 | **P1** | deviation 四类语义 | — |
| Y-12 | MVP（容忍）/ P1（解析保留） | 未知 extension 不失败（MVP）；已知 extension 声明/保留 P1 | W1 |
| Y-13 | **P1** | feature 裁剪、must/when 求值；MVP 解析器须结构接受内嵌模型中出现的这些语句（§7.2） | — |
| Y-14 | MVP | YANG 1.0/1.1 混合加载 | W1 |
| N-01 | MVP | SSH `subsystem netconf`、hello、能力、session-id、message-id 回传 | W4/W8 |
| N-02 | MVP | EOM 与 chunked 分帧、多 chunk、UTF-8、边界长度 | W4/W8 |
| N-03 | MVP（config + 合成 state） | `<get>`=running config ∪ StateProvider 状态；`<get-config>` config only；**subtree filter 经 `netconf.ParseSubtreeFilter`（容器/列表 key/空叶 presence/内容匹配/未知节点不匹配/xpath 与 select 拒绝）**；任意 operational 数据 P1 | W4/W6 |
| N-04 | MVP | merge/replace/create/delete、default-operation merge/replace/none、nc:operation（含 remove）；**leaf-list 逐值 ValueOps**；`test-option=set` 断言 `operation-not-supported`（test-only MVP） | W4/W2 |
| N-05 | MVP（stop-on-error + rollback-on-error）/ P1（continue-on-error） | 原子写；continue-on-error 拆到 P1；`set` 不支持见 N-04 | W4 |
| N-06 | MVP | 锁/并发/断连释放/`lock-denied` 带 session-id | W4/W2 |
| N-07 | MVP | copy-config running↔candidate/startup；delete-config 仅支持 startup，running/candidate 均 `operation-not-supported` | W4/W2 |
| N-08 | MVP | candidate 隔离、commit、discard-changes（需求明确 MVP） | W4/W2 |
| N-09 | **P1** | confirmed-commit/cancel-commit | — |
| N-10 | MVP | validate 合法/非法、不改变数据、error-path | W4/W2 |
| N-11 | **P1** | YANG RPC 调用（需求把 rpc 列 P1）；内置处理器在 P1 启用后可用 | W6/W4 |
| N-12 | **P1** | action 调用 | — |
| N-13 | MVP | rpc-error 字段完整、error-path 统一规范（§8.1） | W4 |
| N-14 | MVP | close/kill-session；kill 自身/不存在 → invalid-value；释放锁 | W4 |
| N-15 | **P1** | create-subscription/通知（需求把通知列 P1） | — |
| N-16 | **P1** | replay | — |
| N-17 | MVP（yang）/ P1（yin） | get-schema identifier/version/format=yang；yin → operation-not-supported | W4/W1 |
| N-18 | MVP | yang-library + netconf-state/ capabilities+schemas 经 StateProvider；与 RESTCONF 一致；sessions/statistics P1 | W4/W5/W6/W7 |
| N-19 | **P1** | NMDA get-data/edit-data | — |
| N-20 | MVP | 多会话并发、message-id 隔离、锁/事务原子 | W4/W2 |
| R-01 | MVP（host-meta + `/restconf/data`）/ P1（`GET /restconf`） | XML 根 `<data>` 断言；host-meta | W5 |
| R-02 | MVP | GET 数据、content 矩阵（state 经 StateProvider；config-only/state-only/混合/根/空 list 的状态码见 §9.2）、depth、fields、filter 子集、404 | W5 |
| R-03 | MVP（POST create）/ **P1**（RPC/action） | 201+Location；**重复 POST → 409 `resource-denied`（RFC 8040 §4.4.1）**；body 恰好一个子资源实例形态（§9.2）；RPC/action 按需求 P1 | W5 |
| R-04 | MVP | PUT 创建/替换、URL/body key 一致性（规范化）、list 条目 JSON 单元素数组/XML 单根、leaf-list/root body 形态（§9.2） | W5 |
| R-05 | MVP | yang-data PATCH merge，原子 | W5 |
| R-06 | **P1** | YANG Patch（RFC 8072） | — |
| R-07 | MVP | DELETE 204/404 | W5 |
| R-08 | MVP | JSON/XML 协商：不支持 Content-Type 415、无法满足 Accept 406；错误体按 Accept | W5 |
| R-09 | MVP | JSON/XML 往返（identityref/leaf-list/empty/anydata 同编码/module 前缀）；**RFC 7951：int64/uint64/decimal64 为 JSON string（32-bit 及以下为 number）**；leafref→int64/decimal 字符串与 uint32/bool/enum 类别；**XML prefix≠module、instance-id 双引号/`[pos]`**；anydata 跨编码 P1 | W3/W5 |
| R-10 | MVP | 错误模型标签/HTTP 状态/错误体 | W5 |
| R-11 | MVP（yang-library）/ P1（restconf-monitoring） | 两协议模块清单一致 | W5/W6/W4 |
| R-12 | MVP | Basic 认证 200/401 | W5/W6 |
| R-13 | **P1** | SSE/streams | — |
| R-14 | **P1** | action/RPC 跨协议一致性 | — |
| X-01 | MVP | RESTCONF 写 → NETCONF get-config 读，反向；XML/JSON 等价（anydata 同编码） | W8 |
| X-02 | MVP | mandatory/unique(直接子 leaf)/leafref/range 校验与原子性；must/when 部分 P1 | W8/W2 |
| X-03 | **N/A（MVP）** | 重启持久化不做；startup copy-config 属 N-07 MVP；持久化 P1/P2 | — |
| X-04 | MVP（P0 构造烟测）/ P1（action/RPC/通知运行时） | 最小 example-system 构造；action/notification 运行时 P1；P1 时用内置处理器 | W7/W8/W6 |
| X-05 | MVP | yang-library/get-schema 与模型清单（name/revision/namespace/features/deviations/module-set-id）一致；manifest.json 随 M4；schema 下载 P2 | W1/W4/W5/W7 |

门禁说明：`N-03`/`N-18`/`R-02`/`R-11` 依赖 `StateProvider`（W6）；`N-05` 与 `R-03/R-14` 的拆分即上表；ask 与 research 冲突处（N-11/N-12/N-15/N-16/R-06/R-13/R-14 为 P1）按 ask 执行并在上表显式标注。W8 在 `e2e/README.md` 与测试文件名中按本表实现；MVP 测试默认在 `-tags=e2e` 下运行，P1 测试额外需 `LIGHTY_E2E_P1=1`。

---

## 10. 性能设计要点与基准契约

### 10.1 设计要点（映射到预算）

| 手段 | 影响的指标 |
|---|---|
| 单一静态二进制，直接 `syscall`/标准库，无 cgo，无 Java/容器启动 | startup_ms、binary_mb、rss_mb |
| 模型内嵌（`go:embed`）+ 手写单遍解析器，编译后丢弃 AST，仅保留紧凑 `Schema` 与 `Source` | startup_ms、yang_parse_ms、rss_mb |
| `SchemaNode.ChildIndex` O(1) 路由；预计算 QName、命名空间、能力 URI | rps |
| COW 不可变快照 + `atomic.Pointer.Load()`：GET 无锁、无整树克隆、无校验（过滤仅建只读视图节点共享子树） | rps、rss_mb |
| 手写 XML/JSON 编码器 + `AppendTree/AppendNode` 拼入单一池化缓冲；GET 路径零反射；`EncodeTreeTo` 用于流式 | rps、startup_ms |
| NETCONF 会话内串行、多会话并发（默认 16 会话、window=1）；SSH 传输少拷贝、消息缓冲复用、8 MiB 上限 | netconf_rps |
| HTTP keep-alive、`sync.Pool` 复用消息/编码临时缓冲（谨慎，避免内存滞留） | restconf_rps、rss_mb |
| 写路径：schema 顺序短路校验；整树校验 O(N)（MVP 已知成本，未作为基准指标；大列表写延迟 P1 优化） | 写延迟（基准未度量） |
| 默认不加载 OpenAPI/大模型集；构建产物无调试膨胀（发布可用 `-s -w`） | binary_mb、startup_ms |
| 基准运行前无残留进程、端口独占、loopback | 可重复性 |

**说明**：预算中的“NETCONF get 吞吐 万级到数万 rpc/s”是**目标而非保证**——按 `get-config`（running、无 filter、小配置）在环回多会话下的实测为准；SSH 加解密、Go 调度与 loadgen 客户端本身都可能成为瓶颈（16 会话 × window=1 的吞吐上限待 G3 实测）。若实测低于目标，先解决每会话瓶颈（编码分配、缓冲拷贝、锁/日志）再调 `BENCH_NETCONF_WORKERS`；报告需同时给出 workers 数、loadgen 的 `ok/errors/seconds` 行以及每会话 rps/延迟分布（只调大 workers 不得掩盖单会话问题）。不得为达标伪造指标（见 §10.4）。

### 10.2 基准可复现性要求

- 在空闲主机上运行（无其他构建/压测并发）；脚本不做 CPU pinning（可选由执行者用 `taskset`/`nice` 外部控制，结果需注明环境）。
- 每次运行记录主机信息（CPU 型号/核数、内核、Go 版本）到备注/提交信息，不写入 `METRIC` 行。
- 所有端口为 loopback：bench 使用 `127.0.0.1:18300`（NETCONF）与 `127.0.0.1:18181`（RESTCONF），可用环境变量覆盖以避免冲突。
- 重复：startup/rss/yang 默认 5 次；吞吐默认 3 次；**每个指标取中位数**（`statistics.median`，偶数样本取中间两值平均）。`binary_mb` 为确定性 stat，单次读取（理由：文件大小不随机）。
- READY 精确匹配与 stdout 纯净：harness 逐行读取 stdout，**在 READY 之前收到任何非 `LIGHTY READY` 的整行（含空行、带前后空白或其他文本）立即失败**（不等超时）；仅当整行严格等于 `LIGHTY READY` 才停表。
- 输出契约校验（第 3 轮加固）：`yang validate` 的 stdout 必须**恰好一行** `OK modules=<n> module-set-id=<64 位小写 hex>`（warm-up 与每次测量都校验）；loadgen 的 stdout 必须**恰好一行** `rps=<float> ok=<n> errors=<n> seconds=<s>`（warm-up 由 loadgen 自身处理），并校验 `ok>0`、`errors==0`、`rps>0`、`seconds>0`——即使进程 exit 0，行格式不符或 errors>0 也失败。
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
| `yang_parse_ms` | 执行完整命令 `bin/lighty yang validate --models $BENCH_MODELS`（`subprocess.run`），用 monotonic 计时，覆盖进程 spawn + 加载内嵌模型与目录模型 + 解析 + 编译 + 输出 + 退出；先做 1 次不计时 warm-up；warm-up 与每次测量均校验退出码 0 且 stdout 恰好一行匹配 `OK modules=<n> module-set-id=<64 位小写 hex>`。 | `BENCH_REPEAT`（默认 5）次；取中位数 |
| `netconf_rps` | 在启动的同一 `serve` 实例上先通过 RESTCONF PUT 写入固定种子数据（`bench/data/seed.json` 到 `/restconf/data/example-system:system`），然后运行 `bin/lighty-bench --protocol netconf --target <netconf addr> --workers $BENCH_NETCONF_WORKERS --warmup $BENCH_WARMUP --duration $BENCH_DURATION ...`。loadgen 建立 `workers`（默认 16）条持久 SSH 会话：密码认证（`admin/admin`）→ 打开 channel `subsystem netconf`（RFC 6242 §4.1）→ 读 server hello（EOM）→ 发 client hello（声明 `base:1.0` 与 `base:1.1`，故使用 chunked 分帧）→ 每条会话同步发送 `<rpc><get-config><source><running/></source></get-config></rpc>`（无 filter，每次新 message-id，收到匹配 rpc-reply 且无 rpc-error 计 1 次成功；window=1）；默认临时主机密钥用 `ssh.InsecureIgnoreHostKey()`（仅基准）。warmup（默认 2s）后开始计时，统计 `duration`（默认 10s）内完成并成功的请求数 ÷ 实际秒数。loadgen stdout 必须恰好一行 `rps=<float> ok=<n> errors=<n> seconds=<s>`；harness 用整行 fullmatch 并校验 `ok>0`、`errors==0`、`rps>0`、`seconds>0`，将该整行写入 stderr 诊断；不满足（含 exit 0 但 errors>0/字段缺失）即失败（不产出指标）。 | `BENCH_LOAD_REPEAT`（默认 3）次；取中位数；另须报告 workers 数与加载行 |
| `restconf_rps` | 同一 `serve` 实例上运行 `bin/lighty-bench --protocol restconf --target <restconf addr> --path /restconf/data/example-system:system --workers $BENCH_RESTCONF_WORKERS --warmup ... --duration ...`（HTTP Basic `admin/admin`，HTTP/1.1 keep-alive，`GET`，`Accept: application/yang-data+json`）。`workers`（默认 16）个并发 worker 各自复用连接，统计 200 响应数（非 200 计 errors）。warmup 后计时 `duration` 秒，rps=成功数÷秒数；errors>0/ok==0 失败。 | `BENCH_LOAD_REPEAT`（默认 3）次；取中位数 |

环境变量（`bench/README.md` 已逐项同步，含 `BENCH_SKIP_BUILD=0`）：`BENCH_REPEAT=5`、`BENCH_LOAD_REPEAT=3`、`BENCH_WARMUP=2`（秒）、`BENCH_DURATION=10`（秒）、`BENCH_NETCONF_WORKERS=16`、`BENCH_RESTCONF_WORKERS=16`、`BENCH_MODELS=models`、`BENCH_NETCONF_ADDR=127.0.0.1:18300`、`BENCH_RESTCONF_ADDR=127.0.0.1:18181`、`BENCH_USERNAME=admin`、`BENCH_PASSWORD=admin`、`BENCH_SEED_JSON=bench/data/seed.json`、`BENCH_SEED_PATH=/restconf/data/example-system:system`、`BENCH_REST_PATH=/restconf/data/example-system:system`、`BENCH_READY_TIMEOUT=10`、`BENCH_RSS_SETTLE=0.25`。`bench/harness.py` 还接受 `LIGHTY_BIN`/`LOADGEN_BIN` 覆盖（自测用，不属于对外契约）。任何新增 env 必须同时更新 harness、bench/README.md 与本段。

种子数据（**已提交 `bench/data/seed.json`**，第 3 轮与 example-system 对齐）：RFC 7951 顶层包装 `{"example-system:system": {...}}`（PUT 到 `/restconf/data/example-system:system`），**含 mandatory `hostname`**（`bench-router`）、`dns-server` 两条、**恰好 32 个 interface 条目**（`eth0`…`eth31`，唯一 key name、mtu 1500、type `example-system:ethernet`、admin-state `up`），约 5.2 KB；example-system 的 list interface **`max-elements 64`**（≥32，避免 seed 被 max-elements 拒绝）；`dns-server`/hostname 满足 typedef pattern/length。契约测试 `bench/test_seed.py`（`make test-harness` 运行）校验：顶层包装、hostname 合法、32 条 ≤ 模型 `max-elements`、唯一 key、mtu/enum/identityref 值合法；harness 的 seed PUT 失败即使整个 bench 失败（保证吞吐指标针对真实数据路径）。M4 升级模型（inet 类型等）时必须同步更新 seed 与 `test_seed.py`。

### 10.4 反作弊与诚实性

- 基准必须真实启动 `bin/lighty serve` 并通过真实 SSH/HTTP 协议客户端访问；不得用内存 mock 或内部函数调用替代。
- 失败即失败：无 `METRIC` 行；不得以 0、空响应或跳过阶段产出“通过”的指标。
- 不得为了数字裁剪校验（GET 无校验是设计，写入必须校验）、绕过认证（基准启用 `admin/admin` 认证，loadgen 必须真实认证）、减少 seed 或过滤错误（errors 必须计入并使该轮失败）。
- 报告中注明测量环境；不得直接引用上游厂商口径数字作为本项目结果。

### 10.5 当前状态（可复现自测）

- 已就位并实现：`bench/harness.py`（严格 stdout/OK/loadgen 行校验）、`scripts/bench.sh`、`bench/README.md`（全量 env/所有权/loadgen 传输契约）、`bench/test_harness.py`（**8 用例仓库内自测**）、`bench/test_seed.py`（**4 用例 seed 契约测试**）、`bench/data/seed.json`（32 interfaces + hostname）；`bench/loadgen/main.go` 为 stub。
- 自测命令：`make test-harness`（先 `python3 bench/test_harness.py` 再 `python3 bench/test_seed.py`）。`test_harness.py` 覆盖：happy path 6 行 `METRIC`（顺序/格式/rps/中位数）、yang 失败无 METRIC、带空白 READY 被拒、**READY 前额外 stdout 行被拒**、**非法 OK 行被拒**、**loadgen errors=1 行被拒**、**loadgen 残缺行被拒**、loadgen 非零退出无 METRIC；使用临时 dummy 二进制，不依赖真实协议栈。`test_seed.py` 覆盖包装/hostname、32 条 ≤ 模型 max-elements、entries 合法性、dns。本轮已运行：8/8 与 4/4 通过（见 §15）。
- 对当前 stub 运行 `bash scripts/bench.sh` 会失败：`yang validate`（stub）在 warm-up 阶段返回退出码 1，stdout 0 字节、退出码 1。真实 `startup_ms/rss_mb/netconf_rps/restconf_rps/binary_mb` 需在组件与 loadgen 落地后测得；**本轮未测真实基准**，当前 stub 二进制约 2.6 MiB 不含协议栈（§15）。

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
- `--models <dir>`：递归加载 `*.yang`（含 `models/std`、`models/examples` 若在目录下；按 §7.2 修订算法，目录同 key 覆盖内嵌）。加载/编译失败：stderr 诊断，退出码 1。
- **凭据校验**：`--username` 或 `--password` 为空 → 用法错误退出码 2（CLI 不提供禁用认证；唯一禁用方式是嵌入方 `Config.DisableAuth=true`）；凭据经 `server.Config` 由 `internal/server` 构造 `Services.Auth`，协议包不接触凭据。
- 就绪：两个监听绑定成功且开始服务后，向 **stdout** 打印恰好一行 `LIGHTY READY\n`（无前缀/时间戳/前后空白/额外输出；此后 stdout 不再输出任何内容；harness 精确整行匹配）。日志/诊断全部去 stderr（`slog` 默认）。
- 生命周期：阻塞等待 `SIGINT`/`SIGTERM`；收到后 graceful shutdown（停止接收、关闭会话、释放锁、5 秒超时），退出码 0；shutdown 出错退出码 1；启动失败（端口占用、模型错误、密钥错误）退出码 1 且不打印 READY。第二次信号可立即终止。
- SSH 主机密钥：未给 `--host-key` 时每次启动生成临时 Ed25519 密钥（loadgen 用 `InsecureIgnoreHostKey`；交互客户端需 `StrictHostKeyChecking=no` 或接受新密钥）；生产应提供 PEM。
- 认证：单用户（`--username`/`--password`）用于 NETCONF 密码认证与 RESTCONF HTTP Basic。
- 用法错误（未知 flag/多余参数/空凭据）退出码 2。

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
- 实现状态：`version`、`yang validate`、`serve`（含 `LIGHTY READY`、SIGINT/SIGTERM 优雅退出、空凭据/`--models` 校验）全部按契约工作；e2e 见 `bash scripts/acceptance.sh`。`make test` 跑默认门禁；`make e2e` 跑 `-tags=e2e ./e2e/...`。

### 11.5 公开 SDK 契约（`pkg/lighty`；MVP 边界）

```go
type Config struct {
    Models       []string
    NetconfAddr  string
    RestconfAddr string
    Username     string
    Password     string
    DisableAuth  bool
    HostKeyPath  string
    Logger       *slog.Logger
}
func DefaultConfig() Config
func Start(cfg Config, opts ...Option) (*Controller, error)
func StartContext(ctx context.Context, cfg Config, opts ...Option) (*Controller, error)
func New(cfg Config, opts ...Option) (*Controller, error)
func (c *Controller) Start(ctx context.Context) error
func (c *Controller) Stop(ctx context.Context) error // Close 为别名
func (c *Controller) Wait()
func (c *Controller) NetconfAddr() string  // 实际绑定地址（支持 ":0" 临时端口）
func (c *Controller) RestconfAddr() string // 实际绑定地址
func (c *Controller) DataStore() *DataStore
const Version = "0.1.0-dev"
```

> 第 5 轮集成对齐：任务要求的 5 行入口是 `Start(cfg)`（`Config` 构建器方法 `With*` 或 `Option` 均可）；`StartContext(ctx, cfg)`/`New` + `Controller.Start(ctx)` 提供上下文控制。控制器类型命名为 `Controller`（`Node` 已用作公开数据树节点类型）。

- 默认值：空地址 → `127.0.0.1:8300` / `127.0.0.1:8181`；`DisableAuth=false` 且用户名/密码**都**为空 → `admin/admin`；只设其一 → 错误；`DisableAuth=true` → 不认证且忽略凭据（**嵌入方禁用认证的唯一方式**）；`Logger` nil → `slog.Default()`（stderr）。
- `NetconfAddr()/RestconfAddr()` 返回 `Runtime` 记录的**实际绑定地址**（`netconf.ListenAddr()`/`restconf.ListenAddr()`），不是配置字符串；使用 `:0` 时**进程内 SDK 调用方**据此连接（in-process SDK 测试可用 `:0`）。**CLI 黑盒契约不发布实际端口**（stdout 仅精确 `LIGHTY READY`，日志在 stderr）：黑盒 e2e 必须自己预留空闲 loopback 端口（bind `127.0.0.1:0`→取 port→close）并显式传给 `--netconf-addr/--restconf-addr`，遇 bind 竞态重试；不得依赖 `:0` 端口发现（`e2e/README.md`）。
- SDK 边界：提供启动/关闭/实际地址/版本，以及公开 `DataStore` 读写封装（`Snapshot/Apply/Replace/Validate/Clear/Commit/DiscardChanges`，签名只使用公开 `Tree`/`Node` 等类型，不暴露 `internal/*`）；**Schema 访问、RPC 注册、通知发布的公开 API 仍为 P1**（内部可通过 `server.Runtime.Services()/RPC()/Notifier()/State()` 使用，供本仓库 e2e/测试）。

---

## 12. 模块并行施工边界

### 12.1 工作流与文件所有权

| 工作流 | 独占目录/文件 | 可立即开工？ | 依赖（只读契约） | 验收/交付 |
|---|---|---|---|---|
| W1 YANG | `internal/yang/**`（`internal/yang/*_test.go` 自测） | 是 | `model`+`api`+**`internal/value`（已允许，见 §2.1/§2.2）**；内嵌模型由 W7 提供（`example-system`/`example-augment` 已提交） | `Registry.Load` 实现 §7.2（修订选择、`LeafRefTarget`、`Pattern.Re`、`Module.Features`、**`OrderedBy`**、内嵌 P1 语句/相对·绝对 augment 结构解析、未知 extension 容忍）；**用 `value.ParseDefault(schema,t,module,prefixes,lexical)`（W1 构建 prefix→module 映射）规范化 `Default/HasDefault/Defaults`**；**`value.ParseLeafRefPath` 规范化 `LeafRefPath`（相对须 `../` 开头）并静态解析目标**；W1 单测见 §7.2；`make test`、`lighty yang validate` 可用 |
| W2 值层+Datastore | `internal/value/**`（**W2 所有并唯一修复；第 4 轮已修 RFC 7951/JSON 词法/base64/pos/双引号/prefix default/LeafRefPath 相对**）、`internal/datastore/**` | 是 | `model`+`api`；`internal/value` 已可用；schema 可手建 | 保持 value 单测并优先修复缺陷（§5.5/§12.2）；实现 `api.DataStore` 全语义（§6）：`value.Validate` + `ParseLeafRefPath` AST require-instance（**NodeList 透明层 §6.5**）；**leaf-list `ValueOps` 逐值 merge/create/delete/remove、`PathStep.Position`**；COW、锁、错误映射；Def/Op/ValueOps 契约测试；leafref 相对 `../`/current()/删除拒绝单测；`-race` 通过 |
| W3 Codec | `internal/codec/**`（含已实现 `xmlprefix.go`） | 是 | `model`+`api`+`internal/value`；测试可手建 `model.Schema` | 实现 `api.Codec`（§5.3/§7.1）：**RFC 7951 类别（int64/uint64/decimal JSON string）**、`EditAttrs`（**重复 leaf-list 聚合 Values+ValueOps**）、`Append/To`、`EncodeErrors`、RESTCONF XML 片段（不包 `<data>`）；值规则全部调用 value；`ResolveIdentityRefXML`/`ResolveInstanceIDXML`（含双引号/位置）**仅 XML**；**不得解析 subtree filter**；leafref/64-bit/decimal JSON 往返与 prefix≠module 单测（R-09） |
| W4 NETCONF | `internal/netconf/**` | 是（可用 fake Store/Codec） | `model`+`api`+`internal/value`+`x/crypto/ssh` | SSH `subsystem netconf`（+shell/exec）、hello/分帧、**能力用 `Capabilities()` 单一来源**、默认常量、全部 MVP 操作、`EditsFromTree`（merge/replace/none/remove/leaf-list ValueOps）、**`ParseSubtreeFilter` + filter 匹配（N-03 空叶/内容/未知节点）**、`<get>` 合并 StateProvider、`error-path`；`test-option=set` 拒绝、test-only MVP、`delete-config` 仅 startup；W4/W8 互认；联调 |
| W5 RESTCONF | `internal/restconf/**` | 是（可用 fake Store/Codec；`httptest`） | `model`+`api`+`internal/value`+`net/http` | 路由/CRUD/协商/depth/fields/filter/错误/Basic；URL 键 `value.Parse`；只读视图；`/restconf/data` `<data>` 单根；**list/leaf-list 表示形态、POST/PUT/PATCH body、POST 重复 409 resource-denied、content 状态码矩阵（§9.2）**；RFC 7951 输出按 Value.Kind；状态委托 StateProvider；`EditAttrs=false`；单测覆盖 R-02/03/04/09 |
| W6 Runtime/SDK/CLI | `internal/server/**`、`pkg/lighty/**`、`cmd/lighty/**` | EventBus/RPCRegistry/内置处理器/StateProvider 骨架/配置校验已实现；接线待组件 | 全部组件 | 装配（§2.3）、**StateProvider 合成 yang-library（datastore 用 ds:identity，依赖 ietf-datastores）与 netconf-state（capabilities 调 `netconf.Capabilities(schema)` 与 hello 一致）**、静态认证、实际地址；SDK；CLI READY；内置处理器 `example-p1:ping`/`example-system:reset-interface`；`make test`/`test-harness` |
| W7 模型与示例 | `models/**`、`examples/**`、`bench/data/seed.json` | 是 | 官方 RFC/IANA 文本；W1 解析覆盖；example-system/example-augment 已提交 | **G1 前半：`models/std` P0（含 `ietf-datastores@2018-02-14`）+ 核对 P0 import 闭包 + `manifest.json`（deps/sha256）**；M4：example-system 升级 inet 类型、`example-p1`（`example-p1:ping`）/ext/deviation；模型变更同步 seed 与 `test_seed.py`；修订算法与 W1 一致 |
| W8 基准与 e2e | `bench/loadgen/**`、`bench/harness.py`、`bench/test_harness.py`、`bench/test_seed.py`、`bench/README.md`、`bench/data/**`、`e2e/**`、`scripts/bench.sh` | loadgen 可立即实现；e2e 等协议落地 | `api`/CLI 契约；§9.4 门禁；可启动真实二进制 | loadgen 两协议、真实 bench 6 指标、harness 8 用例 + seed 4 用例保持通过；e2e 按 §9.4 拆 MVP/P1；**新增 N-03 filter（空叶/内容/未知节点）、Y-04 相对/绝对 augment、Y-07 相对 leafref、R-09 RFC 7951 64-bit/decimal 与 instance-id 向量**；黑盒端口外部预留 |

### 12.2 协作规则（避免冲突）

1. **契约冻结与 value 修复流程**：`internal/model`、`internal/api`、`internal/value`（API 与语义）只读；发现缺字段/方法 → 向架构师提出变更（附用例），由架构师统一改代码+本文+通知；禁止某个工作流私自扩展共享类型或改签名。包内新增导出接口可以，但不得暗示其他包依赖（跨包依赖必须走 `api`/`internal/value`）。**`internal/value` 由 W2 所有并唯一修复**：W3/W4/W5/W1 不得复制/绕过/自行修补；发现缺陷在自身测试留最小复现并交 W2，W2 视作 blocking 优先修复（不排队），修复必须带回归单测并同步 §5.5/§7.2/§15；W1 已获准 import `internal/value`（§2.1/§2.2）。
2. **不跨目录修改**：每个工作流只改自己表格中的路径；需要对方改动（如 codec 加辅助方法、yang 暴露字段）→ 在 `api`/`model`/`internal/value` 之外不得直接依赖，改为在 issue/交接说明中提出。`Makefile`、`README.md`、`docs/ARCH.md`、`.gitignore`、`go.mod` 由架构师维护（新增依赖需架构师批准；只允许标准库与 x/crypto）。
3. **Mock 与测试边界**：各协议包自带 fake `api.DataStore`/`api.Codec`（测试内，不导出到生产包）进行单元测试；集成/e2e 在 `e2e/` 统一做，不在协议包内启动完整 server；内置示例处理器/e2e 黑盒用 CLI 内置处理器，不自造 fixture 协议。
4. **编译断言**：实现包保留 `var _ api.DataStore = (*Store)(nil)`、`var _ api.Codec = (*Codec)(nil)`、`var _ api.SchemaProvider = (*Registry)(nil)`、`var _ api.RPCService = (*RPCRegistry)(nil)`、`var _ api.Notifier = (*EventBus)(nil)`、`var _ api.StateProvider = (*stateProvider)(nil)`。
5. **错误语义一致**：新错误必须使用 §8 的 tag/type；新增条件先查映射表，缺项联系架构师补表；`error-path` 只用 `model.Path.String()`（§8.1）。
6. **日志**：`log/slog`；协议包通过 `svc.Log()` 获取；测试默认不打印 info；禁止 `fmt.Println` 到 stdout（stdout 仅 CLI 契约行）。
7. **并发**：任何共享可变状态必须说明同步方式；包内 `go test -race ./...` 必须通过；禁止在热路径加全局锁；GET 路径不得深拷贝快照（只读视图，§4.3）。
8. **提交/合并顺序**：每个工作流的 PR 可独立合并（各自目录）；`internal/server` 接线 PR 最后合并；`e2e`/基准验收为最终门禁。合并前必须 `go build ./...`、`go test ./...`、`go vet ./...`、`make test-harness`（`bench/test_harness.py` 8 用例 + `bench/test_seed.py` 4 用例）通过；e2e 是独立门禁（`make e2e`，`-tags=e2e`），**不进入默认 `go test ./...`**（避免慢/端口不稳定破坏各工作流合并门禁）；P1 e2e 另需 `LIGHTY_E2E_P1=1`。
9. **测试命名约定**：e2e 文件必须带 `//go:build e2e`；默认 `go test ./...` 只跑单元/契约测试；`Makefile test` 不跑 e2e，`make e2e` 才跑；`bench/test_harness.py`/`bench/test_seed.py` 是可复现 Python 自测（`make test-harness`）；`Makefile fmt` 覆盖 `cmd internal pkg bench models e2e`。

### 12.3 推荐里程碑（与工作流对应）

- **G0（第 1 轮）**：契约冻结 + 骨架可编译 + CLI/bench 契约 + 文档。（已完成：commit 8412f70）
- **G0.5（第 2 轮）**：响应第 2 轮评审——新增 `internal/value` 共享标量层（已实现+单测）、`EventBus`/`RPCRegistry`/内置示例处理器/StateProvider 骨架（已实现/已定契约）、codec `EditAttrs`+`Append/To`、`Type.LeafRefTarget`/`Pattern.Re`、`EditsFromTree`/默认常量/SSH 传输契约、最小 P0 `example-system`、认证单一来源、SDK 实际地址/`DisableAuth`/`Logger`、§9.4 门禁表、多修订算法、harness 自测入库与 env 同步、错误路径统一。已达成。
- **G0.6（第 3 轮，本轮）**：响应第 3 轮评审——嵌套 union/严格词法/LeafRefPath AST 与求值契约；XML prefix helper；`Default/HasDefault/Defaults` 规范化；example-system `max-elements 64` + `bench/data/seed.json` + `bench/test_seed.py`；`example-p1:ping` 修正；harness 严格 stdout/OK/loadgen 校验（8 用例）；e2e 端口策略；`test-option=set`/`delete-config` 决策；W1 import value 与 value 修复流程；`content=config` 状态路径 404；Makefile fmt 含 e2e。已达成（见 §15）。
- **G0.7（第 4 轮，本轮）**：独立复核修复——`SubtreeFilter`+`ParseSubtreeFilter` 契约；RFC 7951 64-bit/decimal JSON 字符串（ValueKind/ParseJSON/Validate/测试）；ietf-datastores P0/import 闭包；leaf-list `ValueOps`；严格 base64；instance-id 双引号/`[pos]`；`ParseDefault(prefixes)`；`OrderedBy`；相对 augment/leafref fixture + example-augment；NodeList 透明层；RESTCONF 形态/content 矩阵；`netconf.Capabilities`；JSON number 词法；LeafRefPath 相对强制 `../`。已达成（见 §15）。
- **G1（并行）**：W1 YANG 核心（含修订/LeafRefTarget/Re/Features/OrderedBy/Default(prefixes)/LeafRefPath）+ W3 Codec 基础（RFC 7951/ValueOps/prefix）+ W2 Datastore 核心（ValueOps/Position/NodeList leafref）+ W4 filter parser 可先行单测；**W7 前半优先交付 `models/std` P0（含 ietf-datastores）+ 完整 import 闭包 + `manifest.json` + seed 同步（先于 G2）**；W8 loadgen；W6 StateProvider 字段单测（手建 schema fixture）。
- **G2（并行）**：W4 NETCONF + W5 RESTCONF 实现 MVP 操作（先用 fake 测通）；W1/W2/W3 补齐 P0 全量（grouping/augment/leafref/union/identityref/choice/示例模型）；**W6 StateProvider 在 W7 std 模型落地后实现/测试字段合成（yang-library/netconf-state）**。
- **G3**：W6 装配接线 + SDK + CLI `serve`；首次真实端到端（RESTCONF PUT seed → NETCONF get-config；`<get>` 返回 yang-library）；真实 bench 首测（§10.5）；根据实测调优（不改变契约）。
- **G4**：W8 按 §9.4 落实 e2e MVP 门禁（`-tags=e2e`；外部预留端口）、模型清单/seed 最终核对；基准复测；P1（RPC/通知/YANG Patch/SSE/with-defaults/NMDA/confirmed-commit 等）另立迭代（`LIGHTY_E2E_P1=1`）。

---

## 13. 风险与限制

| 风险 / 限制 | 影响 | 缓解 / 决策 |
|---|---|---|
| NETCONF 吞吐受 SSH 加解密与每会话 window=1 限制；10k–50k rpc/s 是目标非保证 | 默认 16 会话未必达标；只调大 workers 会掩盖单会话瓶颈 | 基准同时报告 workers 数与 loadgen `ok/errors/seconds` 行；若低于目标先解决每会话瓶颈（编码分配、缓冲拷贝、日志、锁）并给出每会话 rps/延迟分布；必要时 P1 才考虑会话内流水线（需重排/关联 message-id） |
| 吞吐目标缺乏上游实测依据 | 可能期望落空 | `docs/research/lighty-baseline.md` 明确未实测上游；本项目 G3 首次真实基准（§10.1/§10.5），以诚实实测为准，严禁占位数字 |
| Go 运行时 RSS 基线 + 实测结构体大小 + COW 写入峰值 | 常驻接近 30MB 上限 | `Node` 实测 176 B（非估计的 120 B）；1000 条 5-leaf 条目约 1.2–1.8 MB；空闲测量；模型精简；写路径分配受控；基准实测；若超限先裁剪 P1 模型/关闭调试日志 |
| default `go build` 二进制含 DWARF，可能接近 15MB；当前 stub 约 2.6 MiB 不含协议栈 | binary 预算超限 | 依赖仅 x/crypto；发布可 `-s -w`；基准度量契约固定默认构建；若超限先裁剪非必要 P1 模型/代码 |
| YANG 语义面大（grouping/augment/leafref/union/identityref/choice/deviation/feature/must-when/XPath） | 实现周期与校验复杂度 | 按 §7.2 明确 MVP/P1/P2；共享标量层 `internal/value` 已实现减少分叉；MVP 不实现 must/when 求值与 deviation，但解析器须结构接受内嵌 P1 语句；编译失败必须可定位；示例模型逐构造验收 |
| leafref 目标类型/删除联动/跨节点约束 | 事务原子性误判；JSON/XML 类型不一致 | `Type.LeafRefTarget` + `EffectiveType` 已闭合类型/JSON 类别；删除联动由写后全树校验（同一事务视图）保证；错误带规范 path（§8.1）；P1 再做增量优化 |
| COW 复制与整树校验成本高于“只复制路径”直觉 | 大列表写延迟 O(宽度)+O(N) 校验；非当前基准指标 | §3.2 已诚实说明；小 seed（32 interfaces）可接受；P1 优化增量校验/索引不改接口；基准后续可加写吞吐指标（置于 6 项之前并同步文档） |
| 过滤/投影逻辑在协议层重复且可能破坏零复制 | W4/W5 各自实现过滤语义、可能深拷贝 | §4.3 只读视图规则（共享未修改子树、禁整树深拷贝）；GET 路径验收禁止全树 Clone；NETCONF subtree vs RESTCONF fields/depth/filter 语义由 e2e 交叉约束；若重复实现造成坑，架构师登记共享包（当前不新增） |
| 无用户 operational datastore | 任意 `config false` 模型数据不可读 | MVP 提供 `StateProvider` 合成状态（yang-library/netconf-state）；`<get>` 与 `content=nonconfig/all` 使用；完整 operational/NMDA 为 P1；`config false` 不可写 |
| 仅内存、重启丢数据 | 生产可靠性 | 明确 MVP 限制；`startup` 也仅内存；持久化/快照作为 P1/P2 扩展（不改变接口） |
| 临时 SSH 主机密钥 | 客户端需接受变化密钥；非生产安全 | `--host-key` 提供稳定 PEM；loadgen 明确 `InsecureIgnoreHostKey`（仅基准）；文档提醒；P2 密钥管理/权限 |
| 认证仅单用户 Basic/密码、无 TLS/ACL | 生产安全不足 | MVP 明确为开发/轻量部署定位；TLS/ACL/user store 为 P1/P2；CLI 始终启用且拒绝空凭据；`DisableAuth=true` 是唯一禁用方式且仅嵌入/测试 |
| JSON/XML 规范细节（嵌套 union、decimal 严格词法、空白、XML prefix、leafref 目标类型、anydata） | 互操作失败；单测曾漏 | 第 3 轮已修：嵌套 union `jsonCompatible` 放行+递归选择+单测；decimal64 拒绝超 fraction-digits（含零尾）与空白；`ResolveIdentityRefXML/ResolveInstanceIDXML` 处理 prefix≠module；leafref→union/uint/enum/bool 单测；anydata 同编码往返 MVP、跨编码 P1。剩余：JSON number 指数记法 MVP 拒绝（P1）、anydata 跨编码、完整 RFC 向量仍待 W2/W3 扩充与真实双协议 R-09 |
| RESTCONF fields/filter 复杂、RFC 8072/with-defaults 未纳入 MVP | 部分客户端请求失败 | 明确 MVP 子集；不支持查询参数/媒体类型返回规范 400/415/406；P1 补齐 |
| `Error.Path` 线格式曾未闭合 | 两协议输出不一致、不可解析 | 已统一为 `model.Path.String()` 规范 module 名限定 + `\\`/`\'` 转义（§8.1）；`model_test` 覆盖转义；e2e N-13/X-02 断言 |
| YANG 官方模型文本来源/修订/许可 | 无法打包或版本冲突 | 从 RFC/IANA 获取，记录 source+sha256（M4 `manifest.json`）；§7.2 修订选择唯一算法（W1/W7 同一实现）；P1 伴生模型加入前同步结构解析义务 |
| 基准噪声（Python harness、共享主机、预热不足、机器负载） | 指标波动 | 多次中位数；warmup 2s/10s；诊断含 loadgen `ok/errors/seconds`；要求空闲主机；harness 自测入库（`bench/test_harness.py` 8 用例 + `bench/test_seed.py` 4 用例）保证编排与 seed 契约回归可测；严格 stdout/OK/loadgen 校验避免假通过 |
| example-system 与 bench seed 漂移（曾 max-elements 16 vs 32） | seed PUT 触发 invalid-value → bench 无 METRIC | 模型 `max-elements 64`；已提交 32-interface seed（含 mandatory hostname）；`bench/test_seed.py` 校验 32 ≤ max-elements/唯一 key/值域；W7 模型变更必须同步 seed+test；harness PUT 失败仍使 bench 失败 |
| XML identityref/instance-id prefix 解析缺契约（曾 value 只收 module 名） | example-system prefix≠module 导致 unknown identity；W3/W4/W5 各自实现 | §5.3/§7.1 明确 codec 在 value.Parse 前按 xmlns 作用域解析；共享 `codec.ResolveIdentityRefXML/ResolveInstanceIDXML` 已实现+单测；JSON 不调用；未绑定前缀 unknown-namespace |
| LeafRefPath 序列化/求值器曾无定义 | W1 生成与 W2 求值不兼容，Y-07/X-02 返工 | §7.2 精确 grammar + 9 组向量 + AST `value.ParseLeafRefPath`（已实现+单测）；§6.5 明确 W2 求值规则（相对/绝对、谓词/current()、无谓词 list 分支、目标值匹配、删除拒绝）；W1/W2 共用 AST |
| e2e 黑盒曾计划用 :0 发现端口（CLI 不输出端口） | 无法连接真实 serve 进程 | CLI 契约不发布端口；`e2e/README` 改为外部预留空闲 loopback 端口并显式传参+bind 竞态重试；`:0`+实际地址仅用于进程内 SDK |
| `test-option=set` 与 `delete-config` candidate 语义偏差 | e2e 预期与实现不一致 | `set` 明确 `operation-not-supported`（MVP 不绕过校验）；`delete-config` 仅 startup，running/candidate 均拒绝；写入 §9.1/§9.4 N-04/N-05/N-07 |
| StateProvider 字段合成依赖 M4 标准模型 | G2 被 M4 阻塞 | §12.3 将 W7 `models/std`+manifest+seed 提前到 G1（先于 G2）；W6 先用手建 schema 写字段单测，模型落地后联调；seed 已提交 |
| 共享 value 层多消费者缺陷排队 | 一个值层 bug 阻塞 W1/W3/W4/W5 | §12.2 明确 W2 唯一修复、blocking 优先、必须带回归测试；第 3/4 轮嵌套 union、RFC 7951、pos 等即按此修复；W3/W4/W5 不得绕过 |
| **NETCONF subtree filter 曾无法经严格 codec 表达** | N-03 空叶/未知节点/内容匹配不可实现，W4 被迫自写 | 第 4 轮新增 `model.SubtreeFilter`（§4.4）+ `netconf.ParseSubtreeFilter` 授权（permissive、不经 codec；§9.1）；N-03 门禁覆盖容器/列表 key/空叶/内容/未知节点/xpath+select 拒绝；W4 实现并单测 |
| **RFC 7951 64-bit/decimal 曾误作 JSON number** | int64/uint64/decimal64 编码类型错误；decimals/counters 互操作失败 | 第 4 轮 `ValueKind` 增 KindInt64/KindUint64；`KindDecimal` 归 JSON string；`IsNumber` 仅 KindInt/KindUint；`ParseJSON`/`Validate`/`jsonKindForValue` 按 RFC；`value_test TestRFC7951Int64Uint64DecimalJSONStrings` + model 测试；W3 编码按 `Value.Kind.IsNumber()` |
| **ietf-datastores 曾缺失于 P0** | Y-01 yang-library 加载失败、N-18/R-11/X-05 状态无法组装 | 第 4 轮提升 `ietf-datastores@2018-02-14` 到 P0；`models/std/README` 与 §7.3 记录 P0 import 闭包；W7 G1 提取实际 imports 并写 manifest.deps |
| **leaf-list 逐值 nc:operation 曾无法表达** | 同 leaf-list 不同值 delete/create/remove 丢语义 | 第 4 轮 `Node.ValueOps []EditOp` + `ValueOp(i,inherited)`（§4.3/§6.2）；codec XML EditAttrs 按顺序聚合 Values+ValueOps；datastore 逐值应用；EditsFromTree none 对显式 ValueOps 发 leaf-list 路径 edit；W2/W3/W4 单测 |
| **internal/value 曾接受 CR/LF base64、拒双引号/`[pos]` instance-id** | Y-10/R-09 负例不符 RFC | 第 4 轮 `isStrictBase64` 预检拒 CR/LF/空白；`PathStep.Position` + 双/单引号解析；ordered-by user 校验；codec helper 双引号透传；测试覆盖 |
| **ParseDefault 曾无 prefix 映射且 registry/README 写 Parse** | W1 对 exsys:/if: 默认值失败、契约矛盾 | 第 4 轮签名加 `prefixes map[string]string`；W1 构建 prefix→module；string 不误改写；文档/registry/README 统一 `ParseDefault`；测试覆盖本模块/导入 prefix |
| **OrderedBy 曾缺字段/相对 augment 无 fixture** | Y-04 相对路径不可验、排序语义无元数据 | 第 4 轮 `SchemaNode.OrderedBy`；example-system 增加相对 augment 与相对 leafref；新增 `example-augment` 绝对跨模块 augment；§7.3/§9.4 同步 |
| **RESTCONF 集合 XML/JSON、POST body、content 状态码曾未固定** | W5/W8 各自理解、e2e 断言分歧 | 第 4 轮 §9.2 完整表格：JSON list 数组/单条目单元素数组；XML 集合 >1→400 invalid-value、0→404、1→单根；POST 重复 409 resource-denied；PUT/PATCH body 形态；content 过滤目标/wrapper/404 矩阵；R-02/03/04/09 门禁更新 |
| **netconf-state capabilities 与 hello 可能重复实现** | N-18/R-11/X-05 漂移 | 第 4 轮 `netconf.Capabilities(schema)`/`ModuleCapability` 单一来源（已实现+单测），W4 hello 与 W6 state 共用 |
| **手写 JSON codec 可能把 `+5`/`007` 当 JSON number 传入** | 非法 JSON 词法进入 datastore/校验 | 第 4 轮 `isJSONNumberToken`（RFC 8259）+ int64/decimal JSON string 严格词法；测试 `+5`/`007`/`01`/`.5`/`1e2`/空白均拒；JSON 指数记法明确 P1 |
| **LeafRefPath 曾接受裸相对 QName** | W1 会接受非法 YANG 源路径 | 第 4 轮强制相对路径 `1*("../")` 开头、`..` 仅前导；测试 `exsys:name`、`../a/../b`、`/a/../b` 拒绝 |
| **Value 层与 JSON 边界风险仍存** | 完整 RFC 7950/7951 向量尚未与真实双协议验证 | 第 4 轮新增测试覆盖；真实 R-09/E2E 在 G3/G4；anydata 跨编码 P1；指数记法 P1；`go test` 仅为单测证据 |
| `go.mod` 间接依赖 x/sys / go.sum 额外项 | 与“仅 x/crypto”字面要求差异 | 直接依赖仅 x/crypto；x/sys 为 x/crypto 模块元数据要求的间接项；实际构建仅导入 x/crypto 包（`go list -deps`）；已选 x/crypto v0.55 以遵守 go 1.25；`go.sum` 实际额外为 x/term（x/net/x/text 不在 go.sum），`go list -m all` 因网络未完整验证（§15） |
| 并行施工接口漂移/冲突 | 集成返工 | §12 规则：契约冻结、目录独占、api 聚合、合并顺序、每日 `go build/test`+harness 自测门禁；e2e 用 build tag 不拖慢默认门禁 |
| e2e 用例若进默认 `go test` 会慢/不稳定 | 合并门禁被破坏 | 约定 `//go:build e2e` + `make e2e`；P1 需 `LIGHTY_E2E_P1=1`；默认 `go test ./...` 不编译 e2e |
| SDK 公开能力仅启动/关闭/地址 | 嵌入方无法读写数据/注册 RPC/发通知 | 明确 §11.5 MVP 边界；数据/RPC/通知公开 API 为 P1；内部 `server.Runtime.Services/RPC/Notifier/State` 供本仓库测试；不再宣称 MVP SDK 可业务读写 |
| 无 `confirmed-commit` / `cancel-commit` | 部分 NETCONF 客户端依赖 | 明确 P1；不声明 capability；收到返回 `operation-not-supported` |
| 无持久化锁/会话 | 重启清空 | 符合内存模型；文档说明 |
| 上游 lighty 资料多为静态阅读、未实测 | 引用性能数字口径不可靠 | 不把厂商数字当目标；本项目自行基准（lighty-baseline 已强调）；protocol-scope 仅作范围依据；§9.4 显式门禁 |

---

## 14. 关键决策摘要（便于评审与回溯）

1. **QName 用 module 名**（非 prefix/namespace），运行时统一、无歧义；prefix/xmlns 只在 codec 边界转换。
2. **Value = Kind + 规范词法字符串**，使值可比较、跨协议精确（decimal/int64/uint64）、JSON 类型通过 Kind 保留；避免 `any` 类型推断不一致。**规范化/解析/校验唯一实现为 `internal/value`**（Parse/ParseJSON/Validate/EffectiveType/ParseInstanceID）；leafref 值采用 `Type.LeafRefTarget` 的目标类型 Kind（RFC 7951 §6.1）；union JSON 按类别选成员；identityref 严格派生（base 不可作值）；`KindLeafRef` 不再由解析产生。
3. **数据树按 schema 塑形**（Container/List/ListEntry/Leaf/LeafList/Any），列表条目独立切片；节点携带 `Def *SchemaNode`（入参必须非 nil 且指针等于路径 schema 节点，错误 `bad-element`；datastore 不重绑）；编解码/校验 O(1) 定位 schema；存储节点 `Op` 恒为 `OpNone`（输入树只读，datastore 副本清零）。允许协议层只读视图节点（共享子树，禁整树深拷贝）。
4. **Choice/case 不进入数据/路径/线格式**，`ChildIndex` 穿透展开；choice 互斥由校验保证。
5. **COW 不可变快照 + 原子指针发布 + 引擎级写互斥**：读无锁、事务天然原子/回滚、`Snapshot` 可长期持有；以写分配换读吞吐（读主导场景）；诚实承认祖先 map/slice 整体复制与整树 O(N) 校验成本。
6. **锁按会话属于 datastore**；`SystemSession` 绕过、空会话不能加锁；RESTCONF 以 `"restconf"` 会话遵守锁；commit 检查 running+candidate；断连释放。
7. **三配置 datastore 仅内存；无用户 operational datastore，但有 `StateProvider` 合成状态**（yang-library/netconf-state，由 `internal/server` 实现）；`config false` 不可写；`<get>`=running config ∪ state，`<get-config>` 仅 config；RESTCONF `content=nonconfig`=state、`all`（默认）=config∪state；重启为空。
8. **错误统一为 `model.Error`**（type/tag/path/message/app-tag/info），一处映射表驱动 NETCONF/RESTCONF 输出；`error-path` 两协议统一为 `model.Path.String()` 规范 module 名限定 + 转义；未知错误兜底 `operation-failed`。
9. **NETCONF 角色为服务端**；SSH 必须接受 `subsystem netconf`（另接受 shell/exec）；hello 后按协商 EOM/chunked；默认值集中常量（hello 10s/idle 5m/write 30s/msg 8 MiB/sessions 256）；能力 = base 1.0/1.1 + writable-running + candidate + validate + startup + rollback-on-error + 模块能力；`edit-config` 用 `DecodeOptions.EditAttrs` + `EditsFromTree`（merge/replace/none；remove MVP 支持；codec 不接收 default-operation）；RPC/通知/confirmed-commit/NMDA/with-defaults 为 P1；TLS/url/xpath/call-home 等 P2。
10. **RESTCONF MVP** = host-meta + data CRUD（GET/POST/PUT/PATCH merge/DELETE）+ JSON/XML + content/depth/fields/filter 子集 + RFC 8040 错误 + Basic + yang-library/netconf-state（经 StateProvider）；`/restconf/data` XML 单根 `<data xmlns=ietf-restconf>`；URL key 经 `value.Parse` 规范化；`EditAttrs=false`；operations POST/actions/YANG Patch/SSE 为 P1；TLS/ETag/schema 下载 P2。
11. **统一 `api.Services` 依赖注入**；协议包只依赖 `api/model`/`internal/value`；`internal/server` 唯一装配点（EventBus、RPCRegistry+内置示例处理器、StateProvider、静态认证单一来源）；SDK/CLI 薄封装；SDK 返回**实际绑定地址**并支持 `DisableAuth`/`Logger`，数据/RPC/通知公开 API 为 P1。
12. **CLI/bench 契约硬编码进脚本与文档**：stdout 纯净（精确 `LIGHTY READY` / `OK modules=...` / `lighty <version>`），日志 stderr；bench 失败不输出 METRIC、严禁占位数字；harness 自测 8 用例 + seed 4 用例入库。
13. **依赖最小化**：仅 `golang.org/x/crypto/ssh`（v0.55.0，兼容 go 1.25），其余标准库；`go.mod` 的 `go 1.25.0` 为 go 1.25 工具链规范写法；go.sum 额外项为 x/term（非 x/net/x/text）。
14. **验收门禁唯一口径为 §9.4**：research P0 与 ask 冲突项（RPC/通知等）按 ask 为 P1；N-05/N-03/N-18/R-03/R-11/X-04 按子范围拆分；X-03 不适用 MVP；e2e 用 `//go:build e2e`，默认门禁不含 e2e。
15. **多修订加载唯一算法**：按 `(name,revision)` 候选、同 key 覆盖、每模块名一个激活修订、显式 revision-date 固定点钉住否则最新、冲突/缺失报错、未选中忽略（§7.2；W1/W7 一致）。
16. **第 2 轮**：只做地基加固——契约修订 + 共享值层/事件总线/RPC 注册表/StateProvider 骨架 + 最小 example-system + harness 自测；协议/YANG/datastore 业务仍为 stub。
17. **第 3 轮**：嵌套 union JSON 递归类别选择（`jsonCompatible` 对 union 放行）+ 单测；严格标量词法（XML 不 trim、decimal64 小数位 ≤ fd、bits/binary 严格、JSON number 无指数 MVP）；XML prefix→module 由 codec helper（`ResolveIdentityRefXML/ResolveInstanceIDXML`）在 `value.Parse` 前完成；LeafRefPath 精确 grammar+AST+W2 求值规则；`SchemaNode.Default/HasDefault/Defaults` 规范词法；example-system `max-elements 64` + seed + `test_seed.py`；`example-p1:ping`；harness 严格校验；e2e 黑盒外部预留端口；`test-option=set` 拒绝；`delete-config` 仅 startup；W1 允许 import value；value 缺陷由 W2 blocking 修复；`content=config` 状态路径 404；Makefile fmt 含 e2e。
18. **第 4 轮（本轮）**：NETCONF subtree filter 专用表示 `SubtreeFilter` + `netconf.ParseSubtreeFilter`（W4 宽容解析，不经严格 codec）；RFC 7951 §6.1 int64/uint64/decimal64 JSON string（ValueKind Int64/Uint64/Decimal；IsNumber 仅 KindInt/KindUint；ParseJSON/Validate/测试）；`ietf-datastores@2018-02-14` 提升 P0 并记录 P0 import 闭包；leaf-list 逐值 op `Node.ValueOps` + EditsFromTree/value datastore 语义；base64 严格预检拒 CR/LF；instance-id 单/双引号 + `PathStep.Position`（ordered-by user only）；`ParseDefault(schema,t,module,prefixes,lexical)`（W1 prefix 映射）；`SchemaNode.OrderedBy`；相对 augment/leafref fixture + `example-augment`；leafref NodeList 透明层；RESTCONF list/leaf-list XML/JSON、POST/PUT/PATCH body、POST 409 resource-denied、content 状态码矩阵；`netconf.Capabilities/ModuleCapability` 单一来源；JSON number 严格词法；LeafRefPath 相对强制 `../`；`EditOptions.TestOnly` 明确 MVP。
19. **本轮仍只做地基/契约/共享底层**：协议/YANG/datastore 业务仍为 stub；真实基准/协议互操作未测（§15）。

---

## 15. 第 4 轮已执行校验（基础事实）

环境：`go version go1.25.4 linux/amd64`；网络无法访问 `proxy.golang.org`（超时），依赖/tidy 校验使用 `GOPROXY=https://goproxy.cn,direct GOSUMDB="sum.golang.org https://sum.golang.google.cn"`；rfc-editor.org 可访问（用于核对 RFC 7950 path-arg/instance-id 语法与 RFC 8040 §4.3/§4.4/§4.9/附录 B 的 list/leaf-list XML 形态、POST 409 resource-denied、PUT/PATCH body、`<data>` 信封、content 示例）。

- `gofmt -l cmd internal pkg bench models e2e`：无输出（`Makefile fmt` 已含 e2e）。
- `GOTOOLCHAIN=local go build ./...`：通过（exit 0）。
- `GOTOOLCHAIN=local go test -count=1 ./...`：通过（exit 0）；测试包：`cmd/lighty`、`internal/codec`、`internal/model`、**`internal/netconf`（新增 Capabilities 测试）**、`internal/server`、`internal/value`、`pkg/lighty`；其余 `[no test files]`。`go test -race -count=1 ./...` 通过。
- `GOTOOLCHAIN=local go vet ./...`：通过（exit 0）。
- `make test-harness`：`bench/test_harness.py` **8/8** 通过（约 9.4s）；`bench/test_seed.py` **4/4** 通过。
- `make e2e`（`go test -tags=e2e ./e2e/...`）：通过（`lighty-go/e2e [no test files]`）；e2e 实现待 G4。
- CLI（`go build -o bin/lighty ./cmd/lighty`，2,730,700 B ≈ 2.60 MiB，不含协议栈）：
  - `bin/lighty version` → `lighty 0.1.0-dev`，exit 0；无参数 → stdout 空、exit 2；
  - `serve --models models --netconf-addr 127.0.0.1:0 --restconf-addr 127.0.0.1:0 --username admin --password admin` → stdout 0 字节、stderr `not implemented`、exit 1；
  - 空凭据 → exit 2；`--models /nope` → exit 1；`yang validate --models models` → stdout 0 字节、exit 1。
- 基准（stub）：`BENCH_SKIP_BUILD=1 bash scripts/bench.sh` → stdout 0 字节、exit 1；stderr `[bench] binary_mb=2.60` 与 warm-up yang validate 失败；**真实基准未测**；`bench/data/seed.json` 已就位（5,235 B）。
- `GOTOOLCHAIN=local GOPROXY=... go mod tidy -diff`：无输出、exit 0。`go list -m all` 因网络超时未完成；`go list -deps golang.org/x/crypto/ssh` 仅 `golang.org/x/crypto/...` 包，无 x/sys。`internal/model` `TestMemoryFootprint`：`Node=176 PathStep=64 QName=32 Value=24`。
- **第 4 轮新增单测实测通过**：`TestNestedUnionJSONAndValidate`、`TestLeafRefToUnionJSON`、`TestRFC7951Int64Uint64DecimalJSONStrings`、`TestInstanceIDDoubleQuotesAndPosition`、`TestLeafRefPathSyntax`（含相对强制 `../`/双引号）、`TestParseDefaultExampleSystem`（含 `exsys:`/导入 `if:` prefix）、`TestSubtreeFilterClassification`、`TestNodeValueOpsCloneAndEffective`、`TestCapabilitiesOrderAndConsistency`、`internal/codec` prefix 双引号/位置用例；binary CR/LF/严格 JSON number 负例在 `value_test`。
- `git`：第 1 轮 `8412f70`、第 2 轮 `4955204`、第 3 轮 `94bf6e6`、第 4 轮提交于本轮末尾（`git status` 干净；`reference/`、`bin/`、`.zcode/`、`__pycache__/` 被忽略）。

**仍未验证（如实）**：真实协议栈的 startup_ms/rss_mb/binary_mb（含协议栈）/netconf_rps/restconf_rps/yang_parse_ms 均未实测；YANG 解析器未实现（`example-system`/`example-augment` 仅静态编写，未用 pyang/yanglint 或 W1 校验；相对 augment/相对 leafref/默认值/OrderedBy 编译待 W1 测试取证）；`models/std` 无 `.yang` 文件，`ietf-datastores` P0 闭包仅文档化，待 W7 交付并核对；协议互操作、SSH subsystem/chunked、subtree filter 解析器、RESTCONF 形态/content、RPC 注册表真实调用、StateProvider 字段合成均待 G1–G4；e2e 黑盒用例未实现；SDK 数据/RPC/通知公开 API 为 P1；`bench/data/seed.json` 仅结构性校验，未经过真实 RESTCONF 校验。

---

*本文与 `docs/research/*.md` 共同构成后续实现的规格来源；实现过程中发现的规格差异必须回写本文或记录在对应 e2e 用例中，不得静默偏离。*
