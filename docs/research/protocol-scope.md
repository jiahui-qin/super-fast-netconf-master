# 协议与模型范围调研（YANG / NETCONF / RESTCONF）

- 日期：2026-12-25
- 参考源码：`/root/netconf/reference/lighty`（只读，lighty 25.0.0-SNAPSHOT）
- 目标：为 Go 重写界定必须实现的 YANG/NETCONF/RESTCONF 协议能力、模型范围、实现优先级与黑盒验收项。
- 说明：本文所有 lighty 结论来自静态阅读源码/POM/样例配置与 `grep`，**本次未运行 Maven 构建或任何 lighty 测试**；凡标“未运行/未找到”的内容均如实标注。标准部分依据 RFC 7950、7951、7952、6241、6242、6243、5277、6022、6470、8040、8072、8341、8342、8343、8344、8525、8526、8528、8639、8641、8650、6991 等。

---

## 0. 结论摘要与范围界定

### 0.1 参考实现实际覆盖的角色

| 角色 | lighty 中是否存在 | 证据 |
|---|---|---|
| NETCONF 南向客户端（连接设备、发 RPC、挂载拓扑） | 存在 | `lighty-netconf-sb` 依赖 `netconf-client-mdsal`、`netconf-topology-single...`、`callhome-provider`，见 `reference/lighty/lighty-modules/lighty-netconf-sb/pom.xml:40-70`；`NetconfBaseService` 明确是“绑定到拓扑中某台设备”的客户端服务，见 `reference/lighty/lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/NetconfBaseService.java:24-38`。 |
| NETCONF 北向服务端（接受设备/网管连接并处理 `<get>`、`<edit-config>` 等） | **未发现实现** | `lighty-modules` 下只有 `lighty-netconf-sb`，无 `netconf-nb` 模块（`ls reference/lighty/lighty-modules`）；源码中无 `get-schema`、`candidate`、`confirmed-commit`、`discard-changes` 实现（见 §0.3）。若 Go 目标是 NETCONF 服务端，必须按 RFC 6241/6242 独立实现。 |
| RESTCONF 北向服务端（HTTP/SSE 暴露数据与操作） | 存在，两套传输 | Jetty/JAX-RS 版 `CommunityRestConf`（`.../lighty-restconf-nb-community/.../CommunityRestConf.java:100-174`）；Netty 版 `NettyRestConf`（`.../lighty-restconf-netty-nb-community/.../NettyRestConf.java:89-133`）。 |
| RESTCONF 客户端 | 未发现 | 仓库只有 RESTCONF server/测试客户端 `RestClient`（`lighty-examples/.../RestClient.java`），无通用 RESTCONF 客户端库。 |
| YANG 解析/校验/绑定 | 依赖 ODL yangtools，而非 lighty 自实现 | `reference/lighty/lighty-core/dependency-versions/pom.xml:77-79` 引入 `yangtools-artifacts 15.1.5`；`reference/lighty/lighty-core/dependency-versions/pom.xml:70-72` 引入 `netconf-artifacts 11.0.2`；`reference/lighty/lighty-core/dependency-versions/pom.xml:89-92` 引入 `ietf-artifacts 2.0.6`。 |

**对 Go 重写的直接含义**：lighty 的协议实现是“RESTCONF 北向 + NETCONF 南向”的组合。若 Go 重写的目标与 lighty 等价，则 RESTCONF 服务端与 NETCONF 客户端是 P0；若 Go 目标是通用 NETCONF/RESTCONF 设备或控制器，则 NETCONF 服务端能力清单同样必须覆盖（本文按“协议能力”列出，并在验收项标注 server/client）。两种角色的 YANG 解析、编码、校验、模型加载是共同底座。

### 0.2 优先级定义

- **P0（必须）**：缺此无法通过核心互操作验收；默认构建必须包含，并在验收测试中逐项覆盖。
- **P1（重要）**：标准可选能力/增强能力；通过 capability/能力协商或配置启用；建议首个正式版本完成，验收列入“应测”。
- **P2（可选）**：高级、部署特定或生态扩展（如 YANG Push、call-home、TLS、schema mount）；可后置，但架构上应预留扩展点。

### 0.3 调研发现的空白与必须补做的部分

1. 仓库内只有 3 个 `.yang` 源文件（`reference/lighty/lighty-models/test/**`）：`toaster@2009-11-20.yang`、`example-data-center@2018-08-07.yang`、`test-models@2018-01-19.yang`（`find reference/lighty -name '*.yang'` 输出 3 条）。**所有 IETF/RFC 标准模型均来自 Maven 构件（`org.opendaylight.ietf.model` / `org.opendaylight.netconf.model` / `org.opendaylight.mdsal.model`），仓库中没有可直接拷贝的 YANG 文件**；Go 重写必须自行从 RFC/IANA 取得并固定 revision，见 §4。
2. `lighty-netconf-sb` 源码中 **没有** `get-schema`、`candidate`、`confirmed-commit`、`discard-changes`、`cancel-commit`、`startup` 的实现痕迹（对 `lighty-modules`、`lighty-core` 做 `grep -rn "candidate|confirmed-commit|discard-changes|cancel-commit|startup"`，仅命中与 NETCONF 无关的 `load-on-startup`/`ModuleStartupException`/BGP 注释；`grep -rn "get-schema|GetSchema|getSchema"` 仅命中 `getSchemaServiceConfig`/`getSchemaService` 等 Java API 名）。这些属于 **协议范围新增项**，本文归入 P1（基线见 §2）。
3. lighty 的 RESTCONF 通过 ODL `restconf-server` / `restconf-nb` 实现，Netty 版默认 `MessageEncoding.JSON` 且 `ErrorTagMapping.RFC8040`（`reference/lighty/lighty-modules/lighty-restconf-netty-nb-community/.../NettyRestConf.java:124-125`），Jetty 版配置默认端口 `8888`、context path `restconf`（`.../RestConfConfiguration.java:37-39`）。Go 重写要自建 HTTP 路由、内容协商、查询参数、错误映射与 SSE。

---

## 1. YANG 1.1 语言特性清单（RFC 7950）

### 1.1 特性与优先级

| 语句 / 特性 | 优先级 | 实现要求 | 验收要点 |
|---|---|---|---|
| `module`/`submodule`、`yang-version`（1.1 与 1.0 兼容）、`namespace`、`prefix`、`revision`、`import`/`include`（含 `revision-date`） | P0 | 解析并构建模块图；按 `revision-date` 精确解析 import；检测重复模块/缺失依赖/循环依赖；支持无 revision 时选最新 revision | 加载 §4 全部模型 + 自编 example 时依赖闭包完整；缺依赖或 revision 冲突时启动失败且报明确错误 |
| `typedef` | P0 | 作用域（模块/子模块）、类型链解析、限制叠加、继承 `default`/`units`；禁止循环定义 | typedef of string/uint/union/leafref 均可用；非法限制报错；数据编码符合 typedef |
| `grouping`/`uses`（含 `refine`） | P0 | 展开到使用点；支持嵌套 grouping、在 container/list/choice/case/rpc/action/notification/input/output/augment 中使用；`refine` 覆盖 description/default/mandatory/config/presence/must/if-feature/min/max 等（按 RFC 7950 允许项）；grouping 本身不可作为数据路径寻址 | schema 树中 uses 位置出现展开后的节点；grouping 名不产生数据节点；refine 生效；RESTCONF/NETCONF 路径只含展开节点 |
| `augment` | P0 | 支持绝对路径（`/mod:node`）与相对路径（在 container/list/choice/case/uses 内）；支持向本模块与被 import 模块增补；增补节点归属 **augment 所在模块** 的 namespace/prefix；目标不存在报错；在 schema 构建阶段完成，先于数据校验与路由 | 目标模块路径下可读到增补节点；XML/JSON 中增补节点使用增补模块命名空间；相对/绝对两类路径均可；错误悬空 augment 被拒绝 |
| `choice`/`case`（含 short-case、`default`、`mandatory`） | P0 | schema 层互斥；short-case（choice 下直接写 container/leaf/list/leaf-list）等价隐式 case；`case` 节点在数据树/线格式中**不出现**；默认 case、mandatory choice（P1）；同层同时出现两个 case 的数据必须拒绝 | 每种 case 可编码/解码；互斥校验；short-case 正常；case 名不出现在 XML/JSON/路径中；默认 case 生效（若实现 P1） |
| `identity`/`identityref` | P0 | 继承/派生关系（`base`）；`identityref` 值按模块限定；抽象 base 不直接作为值；YANG 1.1 多 `base`（P1）；与 `if-feature` 组合（P1） | XML 用 `prefix:identity`、JSON 用 `module:identity` 往返一致；未知 identity 报 `invalid-value`；派生 identity 可赋值；多 base（P1）通过 |
| `leafref` | P0 | 解析相对/绝对路径与 list key 谓词；解析目标 QName（跨模块）；默认 `require-instance true`，校验目标实例存在；YANG 1.1 `require-instance false`（P1）；可作为 list key；删除被引用节点时的联动校验 | 合法引用通过；悬空引用在 edit-config/PUT 时拒绝并给 `error-path`；`require-instance false` 允许悬空（P1）；跨模块引用正确；list key 上的 leafref 有效 |
| `union` | P0 | 成员可为内置类型、typedef、enumeration、identityref、leafref 等；值满足任一成员即合法；按词法/JSON 类型逐一尝试；编码保持原始/规范表示；嵌套 union 与 typedef 组合 | 每个成员类型样本均通过；不在任何成员内报 `invalid-value`；union+typedef+leafref 组合通过；XML/JSON 表现正确 |
| `deviation`/`deviate` | P1 | 解析待偏离模块并与目标模块合并；`not-supported`、`add`、`replace`、`delete` 四类；仅允许在 deviation 模块中声明；偏离结果反映在 schema、yang-library 的 `deviation` 列表与协议行为中；`deviate` 作用于 `uses` 展开节点属于边界（P2） | 被 `not-supported` 的节点从 API/schema 消失；`replace` 的 range/length/mandatory 生效；`add` 的 default/units 生效；`delete` 移除约束；NETCONF/RESTCONF/yang-library 三处一致 |
| `extension`/`argument` | P0 接受，P1 声明，P2 语义 | **P0**：遇到未知 extension 语句必须成功解析并忽略（不得导致模型加载失败）。**P1**：解析本模块 extension 声明与 `argument`（含 yin/name 等），保留 AST 供查询。**P2**：annotation/metadata（RFC 7952，如 `md:annotation`）与运行时元数据附着 | 加载含未知 extension 的模型不报错；含已知 extension 的声明可被读取；P2 注解可出现在 XML/JSON 元数据 |
| `container`、`leaf`、`leaf-list`、`list`（`key`/`unique`/`min-elements`/`max-elements`/`ordered-by`/`presence`） | P0 | 全部解析与 schema 构建；keyless list 仅允许 `config false`；`unique`/`min/max`/`ordered-by user`/`presence` 校验（P1 完整语义） | list key 路由与编码正确；缺 key/重复 key 报错；unique/min/max 校验（P1）；presence 影响节点存在性 |
| `rpc`（`input`/`output`）、`action`、`notification` | P0（rpc/顶层 notification），P1（action、数据节点内 notification） | rpc 输入/输出 schema；action 挂在 container/list 上可寻址与调用；notification 定义事件结构；YANG 1.1 允许 `action`/`notification` 位于数据节点内 | RESTCONF `POST /operations/{rpc}` 与 `/data/.../{action}` 调用成功；NETCONF `<rpc>` 与 action 调用成功；notification 事件可订阅 |
| `anydata`、`anyxml` | P1 | 解析、schema 校验（anydata 为 YANG 1.1；anyxml 两版本）；线格式承载任意 XML/JSON；不能出现在 list key（anydata 限制按 RFC 7950） | XML/JSON 往返；anydata 内容不按 YANG 模型强制校验；anyxml 保留原 XML |
| `feature`/`if-feature` | P1 | 向 schema 传递 feature 开关；支持布尔表达式（`and`/`or`/`not`）；关闭 feature 的节点不出现且不可访问；feature 状态写入 yang-library | 关闭/开启 feature 后 schema 与 API 变化一致；yang-library `feature` 列表正确 |
| `when`/`must` | P1（基础），P2（完整） | `must`/`when` 的 XPath 1.0 求值：P1 覆盖常见谓词、`../`/`/`、`name()`/`current()`/`not()`/`count()`/`contains()`/`=`, `!=`, `and/or`；P2 完整 axes/函数与错误路径定位；`must` 违反返回 `operation-failed`/`invalid-value` 并带 `error-app-tag`/`error-message`/`error-path` | 合法/非法数据；非法时协议返回正确 error-tag 与路径；when false 时节点不存在 |
| 内置类型与限制：`string`、`int8/16/32/64`、`uint8/16/32/64`、`decimal64`（`fraction-digits`）、`boolean`、`empty`、`binary`、`bits`、`enumeration`、`union`、`identityref`、`leafref`、`instance-identifier` | P0 | 全部类型解析、范围/长度/pattern/`range`/`length`/枚举值/位位置校验；RFC 7950 规范表示；JSON（RFC 7951）与 XML（RFC 7950）编码 | 边界值、非法值、空 leaf、bits/enumeration、decimal64 精度与舍入（拒绝多余小数）均正确 |
| `pattern` 的 `modifier invert-match`、`range`/`length` 组合限制、`require-instance false`、`leaf-list` 默认值、`choice default`、多 base `identity` | P1 | YANG 1.1 相对 1.0 的增量语义 | 每项均有正反用例 |
| `config true/false` 继承、state 数据、只读约束 | P0 | `config false` 节点及子树不可写；继承规则；`get-config` 不返回 state，`get` 返回（按过滤）；RESTCONF `content=config/nonconfig/all` | `edit-config`/PUT/PATCH 写 state 节点被拒；`content` 三态结果差异正确 |
| `instance-identifier` | P0 | 解析/编码（XML 带前缀、JSON 字符串），路径指向合法 schema 节点；`require-instance`（P1） | 合法路径往返；指向不存在节点的行为符合要求 |
| 子模块 `include` 的作用域与 `belongs-to` | P1 | 子模块内typedef/grouping/identity 的可见性归属主模块 | 子模块定义在 uses/类型解析时可见；命名空间归属正确 |
| YIN 输入 | P2 | schema 源支持 YIN（XML 表示） | 加载 YIN 与 YANG 等价 |
| Schema mount（RFC 8528）、YANG 1.1 高级 XPath、`deviation` 作用于 `uses`、完整 `extension` 语义 | P2 | 预留扩展点，不作为首个版本门槛 | 单独验收 |

### 1.2 重点语句实现注意事项（按需求特别标注）

1. **grouping/uses（P0）**
   - 解析阶段保留 grouping 定义，构建 effective schema 时复制到每个 `uses` 点；必须处理嵌套 uses、grouping 内引用外部 typedef/identity、grouping 内定义 local typedef/grouping。
   - `refine` 只能修改 RFC 7950 允许的语句；`uses` 本身可带 `when`/`if-feature`，应与 grouping 内 `when`/`if-feature` 叠加（逻辑与）。
   - grouping 不是数据节点：RESTCONF 路径、NETCONF 子树的合法路径都不能出现 grouping 名；schema 查询/路由若暴露内部 AST，需要把 grouping 与数据节点区分。
   - lighty 的 `test-models` 已用 `grouping container-group` + `uses container-group`（含在 case 内与 rpc input/output 内），可作为正向参考：`reference/lighty/lighty-models/test/lighty-test-models/src/main/yang/test-models@2018-01-19.yang:23-33,36-44,59,114-124`。

2. **augment（P0）**
   - 区分两种上下文：模块顶层绝对 augment（路径以 `/` 开头）与数据节点/uses 内相对 augment；相对 augment 的目标路径相对当前节点解析。
   - 增补节点属于 augment 模块的命名空间与 prefix；JSON 顶层/嵌套的模块限定名以增补模块为准；如果增补到另一个模块的容器内，XML 中子元素带增补模块的 xmlns。
   - augment 内可以包含 `uses`、`when`、`if-feature`、`config` 等；构建顺序需保证目标节点已存在（同一批模块内的跨模块 augment 不能依赖解析顺序）。
   - 悬空路径（目标不存在、路径穿过不存在节点、目标不匹配 schema 节点类型）必须在模型加载期报错，而不是运行时静默忽略。

3. **choice/case（P0）**
   - schema 层：case 是 schema 节点但**不是数据节点**，因此 XML/JSON 中不出现 `<case-name>`/`"case-name": ...`；数据树路径从 choice 直接到 case 内部节点。
   - short-case：`choice` 下直接出现 `leaf`/`container`/`list`/`leaf-list`，每项形成隐式 case（case 名与节点同名）。
   - 互斥：同一 choice 下至多一个 case 有数据；若同时提供两个 case 的节点，应在 schema 校验阶段报 `data-exists`/`invalid-value`（按协议场景选择并文档化）。
   - `default` case 与 `mandatory` choice：YANG 1.1 允许 `choice default`；默认值填充与 `with-defaults` 交互需明确（P1）。
   - lighty 的 `test-models` 有 `choice snack` + 两个 `case`（`choice-container`），可用于参照：`.../test-models@2018-01-19.yang:36-55`。

4. **identity（P0）**
   - 支持模块内与跨模块 `base`（QName 解析）；派生 identity 的 QName 由定义模块决定；`identityref` 的 XML 值形如 `prefix:identity-name`，JSON 值形如 `module-name:identity-name`（RFC 7950/7951）。
   - 校验时确认目标 identity 存在且继承自 base；未知/不相关 identity 返回 `invalid-value`。
   - YANG 1.1 多 `base`（P1）：值必须派生自所有 base（或按 RFC 7950 语义，需实现多继承关系闭包）；在 `identity` 上声明多个 `base`。
   - lighty 的 `toaster` 用 `identity toast-type` + 多个派生 identity + `identityref` 默认值，可参照：`.../lighty-toaster/src/main/yang/toaster@2009-11-20.yang:24-59,150-154`。

5. **leafref（P0）**
   - 路径解析：支持相对路径（如 `../name`）、绝对路径（`/exsys:system/exsys:interface/exsys:name`）、带 key 谓词（`/x:list[x:key='v']/x:leaf`，谓词里可出现 `current()`）；解析目标节点必须是 leaf/leaf-list；目标路径中的前缀按当前模块解析。
   - `require-instance` 默认 true：在 edit-config/PUT/PATCH 校验阶段目标实例必须存在；删除被引用实例时，若其他实例仍有悬空 leafref，事务应被拒绝（或按实现选择在提交时统一校验，必须保证原子性）。
   - `require-instance false`（YANG 1.1，P1）只校验路径合法/target 类型，不要求实例存在。
   - leafref 可作为 list key（引用目标 list 的另一个 key），需要避免求值顺序问题。
   - 与 `default`/`mandatory` 的相互作用：默认值必须通过 leafref 校验。

6. **union（P0）**
   - 类型解析：成员可为内置类型、typedef、enumeration、bits、identityref、leafref、instance-identifier 或嵌套 union（RFC 7950 允许 union 嵌套 union，按顺序递归尝试；需防止循环 typedef/union 定义）。
   - 校验策略：按顺序尝试成员，任一通过即合法；需要注意 `string` 成员会吞掉一切词法值，因此顺序影响结果（保持声明顺序）；对 JSON 数字/布尔/字符串类型，先按 RFC 7951 还原 YANG 词法值再匹配。
   - 编码：保持声明类型对应的规范表示；往返（XML/JSON）不改变语义。
   - 错误信息应给出 union 类型/路径，避免只报底层成员错误而掩盖真正原因。

7. **typedef（P0）**
   - 作用域：模块顶层、子模块顶层、`grouping` 内 local typedef（不可被外部引用）、`rpc/action/notification` 内 local typedef。
   - 限制叠加：`typedef A { type string { length ...; pattern ...; } } typedef B { type A { length ...; } }`，限制只能收紧不能放宽（实现时校验交集/包含关系）。
   - 继承 `default`/`units`；`typedef` 的 `type` 不能形成循环；重复 typedef 名在合法作用域内必须报错。
   - `typedef` 名称解析必须考虑 import 的 prefix（`prefix:typedef-name`）与当前模块/子模块。

8. **deviation（P1）**
   - 目标模块加载后应用 `deviation` 模块；`deviate not-supported` 从 schema 移除目标节点（其子树一并移除）；`add` 只能添加原本没有的语句；`replace` 替换目标语句的值；`delete` 删除目标语句。
   - 只允许目标模块的节点作为 deviate 目标；非法目标/不允许的替换在加载期报错。
   - `deviation` 结果必须体现在：schema 树、数据校验、RESTCONF/NETCONF 可见性、`ietf-yang-library` 的 `deviation` 列表。
   - 保留 P2：deviation 目标为 `uses` 展开节点、跨多个 deviation 的冲突合并顺序。

9. **extension（P0 容忍 / P1 解析 / P2 语义）**
   - **P0 底线**：任何未知 extension 语句（带或不带参数字符串/子语句）必须能被词法/语法解析并保留/忽略，而不能导致整模块加载失败；这是加载 IETF、厂商模型的前提。
   - P1：解析 `extension` 声明、`argument`（`yin-element` 等）；允许查询已声明 extension；Known extension 的值（字符串或子语句）需可访问。
   - P2：RFC 7952 annotation/metadata 的编码与运行期元数据（例如 origin/操作属性）；未知 extension 在 XML 输出中的保留策略（通常忽略，如需保留则定义明确规则）。

10. **编码与数据树规则（跨 YANG/协议）**：XML 按 RFC 7950（元素名=节点名、namespace、list 条目无 wrapper、key 作为子 leaf、case 不出现）；JSON 按 RFC 7951（顶层对象带 `module-name:` 前缀、list 为数组、key 为数组元素字段、leaf-list 为数组、`empty` 为 `[null]`、identityref 为 `module:identity`）。这是 NETCONF `<config>`/`<data>` 与 RESTCONF 共用的基础。

### 1.3 YANG 1.0 兼容性

- RFC 6241/6022/6243/8525/8040 等模型均为 YANG 1.0（部分 1.1）模块；加载器必须接受 `yang-version 1`（或缺省 1.0）。
- YANG 1.0 差异：无 `action`/`anydata`/`modifier`/多 base；`require-instance` 在 1.0 的 leafref 中没有；`leaf-list default`/`choice default` 不允许；`notification`/`rpc` 只能在模块顶层。解析器需按版本选择允许语句集合并拒绝版本不合法用法。
- 参考仓库中 `test-models@2018-01-19.yang:2`、`toaster@2009-11-20.yang:3` 为 `yang-version 1`；`example-data-center@2018-08-07.yang:2` 为 `yang-version 1.1` 并使用 `action`，说明同一 schema context 需混合加载 1.0/1.1 模块。

---

## 2. NETCONF（RFC 6241 / RFC 6242 及扩展）

### 2.1 传输与消息分帧（RFC 6242，P0）

| 项 | 要求 | 优先级 |
|---|---|---|
| SSH 传输 | 支持 SSH 承载 NETCONF；server 端提供 SSH listener（或 client 端 SSH 连接）；完成 SSH 认证后进入 NETCONF 会话 | P0（server/client 按角色） |
| 分帧：EOM | 支持 `]]>]]>` 结束符分帧；消息体 XML 1.0/UTF-8；正确识别截断与超长消息 | P0 |
| 分帧：Chunked | 支持 RFC 6242 chunked framing（`\n#<length>\n<chunk-data>\n##\n`，含多 chunk 拼接、长度校验、零 chunk 处理） | P0 |
| 双向协商 | 客户端/服务端均可发送 hello；收到对方 hello 后才可发 RPC；capability 通告与会话状态机 | P0 |
| 消息相关性 | `<message-id>` 原样回传；同一会话内唯一性/并发请求关联；重复/缺失 message-id 的处理策略明确 | P0 |
| 错误与边界 | 非法 XML、未知 namespace、超长消息、分帧错误产生 `malformed-message`/关闭会话；不得崩溃或串话 | P0 |
| 会话终止 | `<close-session>` 优雅关闭；`<kill-session>` 终止指定 session-id；会话结束释放锁与订阅 | P0 |
| TLS（RFC 7589）、call-home（RFC 8071） | 通过 TLS 承载 NETCONF；设备反向连接控制器（lighty 通过 `CallHomeMountService`/`IetfZeroTouchCallHomeServerProvider` 实现，见 `NetconfCallhomePlugin.java:38-60`） | P2 |

### 2.2 Capability 清单

> 说明：除基础能力为 `urn:ietf:params:netconf:base:1.0` 外，RFC 6241 可选 capability URI 形如 `urn:ietf:params:netconf:capability:<name>:<version>`；以下清单以能力语义为主，具体 URI 字符串实现时严格按对应 RFC 文本。server 在 `<hello><capabilities>` 中仅声明已实现能力；client 需能解析任意未知能力并忽略。

| Capability / 能力 | 优先级 | 说明与验收 |
|---|---|---|
| `base:1.0`（RFC 6241 基础） | P0 | 必须声明；包含 hello、rpc、close-session、kill-session 与基本会话模型 |
| `writable-running`（RFC 6241） | P0 | `running` 支持直接 `edit-config`/`copy-config`/`delete-config`（delete-config 语义受限，见下）；若产品设计为只读 running，应在 hello 中不声明并拒绝写入 |
| `candidate`（RFC 6241） | P1 | 独立 `candidate` datastore；edit-config 改 candidate 不影响 running；`commit` 原子发布到 running；`discard-changes` 丢弃；`lock/unlock` 支持 candidate |
| `confirmed-commit`（RFC 6241） | P1 | `commit confirmed` 带 `confirm-timeout`；超时自动回滚；`cancel-commit`；`persist`/`persist-id`；依赖 `candidate` |
| `rollback-on-error`（RFC 6241） | P1 | `edit-config` 的 `error-option=rollback-on-error` 语义；部分失败回滚到操作前状态 |
| `validate`（RFC 6241） | P1 | `<validate>` 对 candidate/running（按 source 定义）执行完整 YANG 校验；错误返回 `error-path`/`invalid-value`/`data-missing` 等 |
| `startup`（RFC 6241） | P1 | 独立 `startup` datastore；`copy-config` running→startup；重启加载；`delete-config` 清空 startup |
| `url`（RFC 6241） | P2 | `copy-config` 的 `source`/`target` 支持 `url`；需限制协议/本地文件风险 |
| `xpath`（RFC 6241） | P2 | `filter` 使用 XPath 1.0（与 YANG XPath 子集区分）；完整 XPath 求值成本高，后置 |
| `notification`（RFC 5277） | P0（建议基线）；若产品明确不需要事件可降为 P1 | 声明 notification 能力；`create-subscription`；NETCONF stream；`eventTime`；通知与 RPC 并发（若声明 `interleave`） |
| `interleave`（RFC 5277） | P2 | 在 RPC 执行期间可插入 notification；需会话级并发写保护 |
| `get-schema`（RFC 6022 / ietf-netconf-monitoring） | P1 | `get-schema` 操作 + `netconf-state/schemas` 列表；`identifier`/`version`/`format(yang|yin)`；`data-missing`/`invalid-value` |
| `with-defaults`（RFC 6243） | P1 | 声明 `with-defaults` 能力及支持模式（`report-all`、`report-all-tagged`、`trim`、`explicit`）与 `default` 属性；RESTCONF 复用 |
| `yang-library` 状态（RFC 8525） | P0（状态暴露），capability 声明按 RFC 8525 | `ietf-yang-library` 的 `yang-library`/`module-set-id` 等状态；与 NETCONF `netconf-state` 一致；旧 `modules-state`（RFC 7895）兼容（lighty 测试直接访问 `ietf-yang-library:modules-state`，见 `CommunityAAARestconfAppTest.java:28`） |
| NMDA `get-data`/`edit-data`（RFC 8526） | P1 | `ietf-netconf-nmda` 的 `get-data`（datastore、subtree/xpath filter、config-filter、max-depth、origin-filter、with-origin）与 `edit-data`；lighty 南向已封装这些参数（`NetconfNmdaBaseServiceImpl.java:59-82,95-112`）；`ietf-datastores`/`ietf-origin` 需一并加载 |
| actions（YANG 1.1 action 的 NETCONF 调用，按所用规范声明） | P1 | 在 NETCONF 中调用 action（设备侧）；与 RESTCONF action 行为一致；lighty 示例仅 RESTCONF action（`RestconfActionsAppTest.java:30-34,89-103`） |
| 订阅动态管理（RFC 8639/8650） | P2 | `establish-subscription`/`modify-subscription`/`delete-subscription`/`kill-subscription`；lighty 在 RESTCONF 侧接入（`CommunityRestConf.java:31-34,131-145`），NETCONF 侧按需 |
| YANG Push（RFC 8641） | P2 | `ietf-yang-push`；周期/按需推送；依赖 RFC 8639/5277 机制 |
| ACL（RFC 8341 / `ietf-netconf-acm`） | P2 | 访问控制模型；若与 RESTCONF 共用鉴权策略则提前到 P1 |

### 2.3 操作清单（RFC 6241 §7/§8、RFC 6022、RFC 8526）

| 操作 | 优先级 | 核心行为 | 典型错误 |
|---|---|---|---|
| `<hello>`（双向） | P0 | 交换 capability、session-id（server→client）；超时/不兼容处理 | `malformed-message`，关闭会话 |
| `<rpc>`（通用包装） | P0 | 携带任意 YANG RPC/action；`message-id` 回传；未知 RPC 返回错误 | `operation-not-supported`、`unknown-element` |
| `<close-session>` | P0 | 优雅结束，完成在途请求，释放锁/订阅/资源 | — |
| `<kill-session>` | P0 | 强制终止指定 `<session-id>`，释放其锁与订阅 | `invalid-value`（session-id 不存在）、`access-denied` |
| `<get>` | P0 | 返回 running 的配置+状态（按 filter）；支持 subtree filter；无 filter 返回全部；支持 `with-defaults`（P1） | `malformed-message`、`invalid-value`（坏 filter）、`too-big`（P2 可选） |
| `<get-config>` | P0 | 按 `<source>`（running/candidate/startup）返回**配置**数据；subtree filter（xpath P2）；不含 `config false` 数据 | `data-missing`（datastore 不存在）、`invalid-value` |
| `<edit-config>` | P0 | `<target>` running/candidate/startup；`default-operation`（merge/replace/none）；`test-option`（test-then-set/set/test-only，P1）；`error-option`（stop-on-error/continue-on-error/rollback-on-error）；`<config>` 内 `nc:operation`（merge/replace/create/delete）及默认操作；schema 校验；锁检查；原子性 | `data-exists`、`data-missing`、`invalid-value`、`missing-element`、`bad-element`、`lock-denied`、`rollback-failed`、`operation-not-supported` |
| `<copy-config>` | P0 | `<source>` running/candidate/startup/url/config；`<target>` running/candidate/startup/url；原子替换目标；target 被锁时拒绝；url P2 | `data-missing`、`lock-denied`、`invalid-value`、`operation-not-supported` |
| `<delete-config>` | P0 | `<target>` 删除非 running 配置（startup/candidate，按产品支持）；**running 不可删除**；lighty 明确对 running 抛前置条件错误（`NetconfBaseServiceImpl.java:113-116`） | `operation-not-supported`/`invalid-value`（target=running）、`data-missing` |
| `<lock>` / `<unlock>` | P0 | 对配置 datastore 加锁/解锁（非 `<config>` 内联）；同一会话可重入/拒绝策略需明确；其他会话写/锁被拒 | `lock-denied`（带 `session-id`）、`access-denied`、`invalid-value`（锁非 datastore） |
| `<validate>` | P1 | 对 `<source>` 的配置数据执行完整校验（含 YANG `must`/`when`/leafref/unique 等）；不修改数据 | `invalid-value`、`data-missing`、`operation-failed` |
| `<commit>` | P1 | candidate→running 原子提交；`confirmed` + `confirm-timeout` + `persist`/`persist-id`；失败保持 candidate 不变 | `data-missing`（无 candidate）、`data-exists`、`operation-failed` |
| `<discard-changes>` | P1 | 丢弃 candidate 变更，恢复为 running 内容（或初始 candidate 状态） | `operation-not-supported`（无 candidate） |
| `<cancel-commit>` | P1 | 取消未完成的 confirmed commit；校验 `persist-id` | `invalid-value`、`operation-not-supported` |
| `<get-schema>` | P1 | 输入 `identifier`、可选 `version`、`format`（yang/yin）；输出 `data`（文本）；与 `ietf-netconf-monitoring` 的 `schemas` 列表一致 | `data-missing`（模块/版本未知）、`invalid-value`（format 非法）、`operation-not-supported`（未声明能力） |
| `<get-data>` / `<edit-data>`（NMDA） | P1 | datastore（running/operational 等）、filter-spec（subtree/xpath）、config-filter、max-depth、origin-filter、negated-origin-filter、with-origin；edit-data 的 default-operation/配置内容 | `data-missing`、`invalid-value`、`operation-not-supported` |
| action 调用（YANG 1.1） | P1 | 按 schema 的 action 路径寻址；input/output 与 RPC 一致；不持久化数据 | 同 RPC/操作错误 |
| `<create-subscription>`（RFC 5277） | P0（与 notification 能力绑定） | `stream`（默认 NETCONF）、`filter`（subtree/xpath）、`startTime`/`stopTime`（replay，P1）；订阅确认；`<notification>` 带 `eventTime`；`replayComplete`；会话结束自动终止 | `invalid-value`（未知 stream/时间）、`operation-not-supported`（未声明）、`resource-denied` |
| 通知 `<notification>`（RFC 5277/6470） | P0 | `eventTime` + 事件负载；NETCONF stream；标准事件（`ietf-netconf-notifications`：config-change、session-start/end 等，P1）；用户模型 notification（如 example `interface-state-change`） | 事件丢序/重复需可测；订阅过滤生效 |

### 2.4 Datastore、锁、提交与校验语义约束

- Datastore 集合：`running`（P0）、`candidate`（P1）、`startup`（P1）；`operational`（NMDA 只读，P1）。能力未声明时访问对应 datastore 返回 `operation-not-supported`/`data-missing`，不得静默当 running 处理。
- 锁：`lock` 与 `edit-config`/`copy-config`/`delete-config` 的交互；锁属于会话；`kill-session`/`close-session` 释放锁；锁定 candidate 不阻塞对其他 datastore 的读取。
- 提交：`commit` 必须原子（失败时候选/运行状态不变）；`confirmed-commit` 超时回滚由服务端定时器触发且对外返回一致状态；取消/持久化语义按 RFC 6241。
- 校验时机：`edit-config` 可包含 `test-option`；`validate` 不应依赖提交；leafref/unique/must/when 等跨节点约束需在同一事务视图内求值，避免逐节点校验产生误判。
- 错误返回：`rpc-error` 元素包含 `error-type`、`error-tag`、`error-severity`、`error-path`（数据错误时）、`error-message`、`error-info`（如 `session-id`、`bad-attribute` 等）；`ok` 回复用于成功且无数据的操作。错误标签至少覆盖：`in-use`、`invalid-value`、`too-big`、`missing-attribute`、`bad-attribute`、`unknown-attribute`、`missing-element`、`bad-element`、`unknown-element`、`unknown-namespace`、`access-denied`、`lock-denied`、`resource-denied`、`rollback-failed`、`data-exists`、`data-missing`、`operation-not-supported`、`operation-failed`、`malformed-message`。

---

## 3. RESTCONF（RFC 8040 及 RFC 8072 / 8639 扩展）

### 3.1 资源与端点

| 端点 | 优先级 | 说明 |
|---|---|---|
| `GET /.well-known/host-meta`（RFC 6415） | P0 | 发现 RESTCONF 根；返回指向 `/restconf` 的 Link。lighty 通过 `JaxRsWebHostMetadata` 提供（`RootFoundApplication.java:16-32`） |
| `GET /restconf` / `restconf-state` | P1 | RESTCONF 根资源状态与能力（`ietf-restconf-monitoring:restconf-state`：capabilities/streams） |
| `/restconf/data/{path}` | P0 | 访问 datastore 数据；顶层模块名限定（`module:node`）；list key 用 `list=key` 形式；leaf-list 值 URL 编码；支持嵌套容器/列表 |
| `/restconf/operations` | P0 | RPC 目录/发现（lighty 测试 `GET restconf/operations` 期望 200，见 `RestconfAppTest.java:59`） |
| `/restconf/operations/{module}:{rpc}` | P0 | `POST` 调用 RPC；输入/输出按 RFC 8040 的 `input`/`output` 包装；也用于 action 调用 |
| `/restconf/data/{path}/{action-name}` | P0 | `POST` 调用 YANG 1.1 action；lighty 示例：`POST restconf/data/example-data-center:device/start` 与 `POST restconf/data/example-data-center:server=server-earth/reset`（`RestconfActionsAppTest.java:30-34,89-103`） |
| `/restconf/streams`、`/restconf/streams/{stream}` | P1 | 列出通知流；`Accept: text/event-stream` 建立 SSE 订阅（若产品要求事件，升级 P0） |
| `/restconf/yang-library-version`、schema 下载（`application/yang`） | P2 | RFC 8040 定义的 schema/版本发现端点，按需实现 |
| `/restconf/data/ietf-yang-library:yang-library`（或旧 `modules-state`） | P0 | 模型清单/状态查询；lighty AAA 测试访问 `restconf/data/ietf-yang-library:modules-state`（`CommunityAAARestconfAppTest.java:28`） |

### 3.2 方法清单

| 方法 | 优先级 | 语义 | 状态码/头部要点 |
|---|---|---|---|
| `GET` | P0 | 读取资源/集合/叶子；查询参数控制过滤/深度/字段/内容类型 | 200 + body；404 `data-missing`；内容协商 |
| `HEAD` | P1 | 与 GET 同语义但无 body；用于存在性/元数据 | 200/404；与 GET 一致 |
| `OPTIONS` | P1 | 返回允许的方法/能力（若实现） | 200 + `Allow` |
| `POST` | P0 | 向容器/列表创建子资源；或调用 RPC/action | 创建 201 + `Location`；RPC/action 200 + output；已存在 409 `data-exists`；校验失败 400 |
| `PUT` | P0 | 对目标资源创建或整体替换（叶子/容器/列表项/leaf-list） | 新建 201、替换 204；URL key 与 body 不一致 400；校验失败 400/409 |
| `PATCH`（`application/yang-data+json/xml`） | P0 | 按 RFC 8040 对目标做 merge 语义更新 | 200/204；不可写/不存在 404/403；错误 body 按接受类型编码 |
| `PATCH`（`application/yang-patch+json/xml`，RFC 8072，P1） | P1 | YANG Patch：`patch-id` + `edit` 列表（`edit-id`、`edit-type` merge/replace/create/delete、`target` instance-identifier、`value`）；原子性；响应 `yang-patch-status` | 200 + status；`ok`/`errors`/`edit-status`；失败不部分提交；lighty 已有 `YangPatchTest` 覆盖 replace（`YangPatchTest.java:53-75`） |
| `DELETE` | P0 | 删除目标资源（叶子/列表项/容器）；不存在按 `data-missing` | 204；404 |

### 3.3 媒体类型与编码

| 媒体类型 | 优先级 | 用途/要求 |
|---|---|---|
| `application/yang-data+json` | P0 | RFC 7951 JSON 编码；请求 `Content-Type` 与响应 `Accept`；lighty RESTCONF 默认 JSON（`NettyRestConf.java:124-125`） |
| `application/yang-data+xml` | P0 | RFC 7950 XML 编码；参考实现与示例均使用（如 `lighty-community-netty-restconf-app/README.md` 的 XML RPC 示例） |
| `application/yang-patch+json` / `application/yang-patch+xml` | P1 | RFC 8072 YANG Patch 请求/响应 |
| `text/event-stream`（SSE） | P1（事件需求则 P0） | RFC 8040 notification/SSE；`Accept: text/event-stream`；心跳/断开重连策略明确 |
| `application/yang` | P2 | 可选 schema 文本下载 |
| 其他（如通用 `application/json`、`application/xml`） | 不作为标准 RESTCONF 输入 | 若为了兼容可接受，但不得替代 `application/yang-data+*` 的标准语义 |

- 内容协商：不支持的 `Content-Type` 返回 `415 Unsupported Media Type`；`Accept` 无法满足返回 `406 Not Acceptable`；错误响应的编码应与请求 `Accept` 一致。
- JSON 编码要点（RFC 7951）：对象顶层/嵌套同名空间规则、模块前缀 `module-name:`、list 数组、list key 字段、leaf-list 数组、`empty` 为 `[null]`、identityref 为 `module:identity`、anydata 任意 JSON。XML 编码要点（RFC 7950）：默认/显式 namespace、list 条目直接出现在 list 元素下、key 作为子 leaf、case 不出现、anyxml 原样 XML。
- 字符集：UTF-8；URL 中 list key / leaf-list 值需 percent-encoding，解析时正确解码（含 `=`、`/`、空值、特殊字符）。

### 3.4 查询参数

| 参数 | 优先级 | 行为 |
|---|---|---|
| `content=config|nonconfig|all` | P0 | 按 `config true/false` 过滤；lighty 测试覆盖 config/nonconfig（`RestconfAppTest.java:61-63`） |
| `depth=N` | P1 | 限制返回层级深度；`1` 仅直接子节点；非法值 400 |
| `fields=...` | P1 | 字段投影/裁剪（RFC 8040 定义的子集选择语法）；保留 key/必要节点 |
| `filter=...` | P1 | XPath 1.0 过滤（与 YANG `when/must` XPath 区分）；错误语法 400 |
| `with-defaults=...` | P1 | 与 RFC 6243 一致的 `report-all`/`report-all-tagged`/`trim`/`explicit`；能力协商/默认模式明确 |
| `pretty-print=true|false` | P2 | 美化输出（JSON/XML）；lighty Netty 默认 `PrettyPrintParam.TRUE`（`NettyRestConf.java:124-125`） |
| `insert=...`、`point=...` | P2 | `ordered-by user` 列表插入位置（first/last/before/after + point） |
| `replay=...`、`start-time`/`stop-time` | P2 | 通知 SSE 重放（与 RFC 5277/8639 协同） |

### 3.5 错误模型

- 错误响应体使用 `ietf-restconf:errors` 结构（XML/JSON 按接受类型编码），`error` 列表元素至少包含：`error-type`（protocol/application/transport/rpc，按 RFC 8040 取值）、`error-tag`、`error-path`（可选）、`error-message`、`error-info`（可选）；可选 `error-app-tag`。
- RFC 8040 的 `error-tag` 到 HTTP 状态映射（实现时严格对照 RFC 8040 表格）：

| error-tag | HTTP 状态 |
|---|---|
| `invalid-value`、`missing-attribute`、`bad-attribute`、`unknown-attribute`、`missing-element`、`bad-element`、`unknown-element`、`unknown-namespace`、`malformed-message` | 400 |
| `access-denied` | 403 |
| `data-missing` | 404 |
| `operation-not-supported` | 405 |
| `data-exists`、`in-use`、`lock-denied`、`resource-denied` | 409 |
| `too-big` | 413 |
| `rollback-failed`、`operation-failed` | 500 |

- 非 YANG 错误：认证失败 `401`（lighty AAA 测试：正确凭据 200、错误凭据 401，见 `CommunityAAARestconfAppTest.java:60-63`）；不支持的媒体类型 `415`；不接受的内容类型 `406`；HTTP 方法不允许 `405`；未知 URL 路径 `404`；请求体为空/JSON/XML 语法错误 `400`。
- 错误路径 `error-path`：尽量给出 RFC 7950 数据路径（带模块名、list key），便于客户端定位；不可写 state 节点应返回 `access-denied` 或 `invalid-value`（文档化并一致）。

### 3.6 通知与订阅

- **RFC 8040 基础**：`/restconf/streams` 列出可用流；`GET /restconf/streams/{stream}` + `Accept: text/event-stream` 建立 SSE；事件包含 `eventTime` 与通知负载；心跳/关闭/错误事件按 SSE 规范。
- **RFC 8639/8650 动态订阅（P2）**：lighty Netty 版显式支持 `establish-subscription`/`modify-subscription`/`delete-subscription`/`kill-subscription`，并在 README 标注 RFC 8639/8650（`lighty-examples/lighty-community-netty-restconf-app/README.md:9-13`）；订阅与传输会话绑定（modify/delete 需同连接，kill 可跨连接），并可通过 `sal-remote:create-data-change-event-subscription` 创建数据变更流。若 Go 实现以 lighty Netty 版为对标，应纳入 P2 并在架构中为会话绑定订阅留出模型。
- **RFC 5277 兼容**：RESTCONF 与 NETCONF 的流/过滤语义应共享同一份流与事件注册表（若同时实现两种协议），避免两套事件模型产生不一致。

### 3.7 安全与部署

- 认证/授权：若启用 AAA，HTTP Basic/Token 与 401/403 映射；lighty Netty 版要求 Basic 认证（README 默认 `admin:admin`），AAA 版用 Shiro；Jetty 社区版通过可替换 `WebContextSecurer`，默认不启用认证（`CommunityRestConf.java:228-244`）。Go 实现应把认证做成可插拔中间件，默认配置需明确是否裸奔。
- HTTP/HTTPS：RFC 8040 默认 HTTP；生产应支持 TLS（P1/P2，按部署）；反向代理/端口/context path 可配置（lighty 默认 8888/`restconf`）。
- 请求体大小、并发、超时、慢客户端（SSE）防护：验收应包含超限/并发用例。

---

## 4. 建议随项目打包的 YANG 模型清单与示例模型

### 4.1 打包原则

1. **仓库中不存在标准 YANG 源文件**：lighty 仅通过 Maven 引入（`ietf-artifacts 2.0.6`、`netconf-artifacts 11.0.2`，见 `dependency-versions/pom.xml:70-72,89-92`），因此 Go 项目需自行获取 RFC/IANA 官方 YANG 文本并固定 revision。
2. 每个模型记录：`name`、`revision`、`namespace`、`source`（RFC/IANA URL 或构件坐标）、`sha256`、依赖列表；提供等价于 lighty `schemaServiceConfig.topLevelModels` 的配置/清单（lighty 配置样例见 `lighty-examples/lighty-community-restconf-netconf-app/src/main/assembly/resources/sampleConfigSingleNode.json:24-48`）。
3. 启动时加载“顶层模型集合 + 传递依赖闭包”，校验 revision/import/namespace，生成稳定的 `module-set-id`（RFC 8525），并拒绝 repetition/冲突/悬空 import。
4. 模型文本可嵌入二进制（`go:embed`）或放 `models/` 目录；允许用户追加/覆盖（覆盖时校验 revision 兼容性与 deviation）。
5. 旧 `modules-state`（RFC 7895）与 RFC 8525 `yang-library` 建议同时可读（lighty 加载的是 `ietf-yang-library` rev 2019-01-04 且测试访问 `modules-state`，见 `RestConfConfigUtils.java:35-37`、`CommunityAAARestconfAppTest.java:28`）。

### 4.2 模型清单与 revision

| 模型 | 建议 revision | 来源 | 优先级 | 说明 / lighty 证据 |
|---|---|---|---|---|
| `ietf-yang-types` | `2013-07-15` | RFC 6991 | P0 | 基础类型（counter/date-and-time/phys-address 等）；`sampleConfigSingleNode.json:27`、`ControllerConfigUtils.java:46-47` |
| `ietf-inet-types` | `2013-07-15` | RFC 6991 | P0 | IP/port/URI 类型；`sampleConfigSingleNode.json:30`、`ControllerConfigUtils.java:52-53` |
| `ietf-interfaces` | `2018-02-20` | RFC 8343 | P0 | 接口配置/状态基础模型；`sampleConfigSingleNode.json:26`、`ControllerConfigUtils.java:44-45` |
| `ietf-ip` | `2018-02-22` | RFC 8344 | P1 | IPv4/IPv6 配置，augment `ietf-interfaces`；**lighty 仓库未引用该模块**（`grep ietf-ip` 无命中），按需求建议加入；依赖 `ietf-interfaces`、`ietf-inet-types` |
| `iana-if-type` | `2023-01-26` | IANA / RFC 7224 注册表 | P1（若使用 `ietf-interfaces` 的 `type` 则为 P0 依赖） | lighty 样例固定 `2023-01-26`（`sampleConfigSingleNode.json:25`）；`ietf-interfaces` 的接口类型 identityref 依赖它；升级需同步 revision |
| `ietf-netconf` | `2011-06-01` | RFC 6241 | P0 | NETCONF 基础操作与 `nc:operation` 等；`sampleConfigSingleNode.json:48`、`NetconfConfigUtils.java:50-51` |
| `ietf-netconf-monitoring` | `2010-10-04` | RFC 6022 | P0（状态/get-schema 支撑） | `get-schema` capability 与 `netconf-state`；lighty `NetconfConfigUtils.java:52-53`、测试引用 `rev101004`（`NetconfBaseServiceBaseTest.java:49-50`） |
| `ietf-yang-library` | `2019-01-04` | RFC 8525 | P0 | 模型清单/`module-set-id`/features/deviations；`sampleConfigSingleNode.json:36`、`RestConfConfigUtils.java:35-36` |
| `ietf-restconf` | `2017-01-26` | RFC 8040 | P0（RESTCONF 必带） | RESTCONF 扩展与 `yang-data` 等；`sampleConfigSingleNode.json:37`、`RestConfConfigUtils.java:37-38` |
| `ietf-restconf-monitoring` | `2017-01-26` | RFC 8040 | P1（RESTCONF 状态） | `restconf-state`（capabilities/streams）；`sampleConfigSingleNode.json:38`、`RestConfConfigUtils.java:39-40` |
| `ietf-yang-patch` | `2017-02-22` | RFC 8072 | P1 | YANG Patch 请求/响应模型；`RestConfConfigUtils.java:46-47`、`YangPatchTest` |
| `ietf-yang-metadata` | `2016-08-05` | RFC 7952 | P1 | annotation 元数据（origin/操作等）；`NetconfBaseServiceBaseTest.java:41-42` |
| `ietf-netconf-with-defaults` | `2011-06-01` | RFC 6243 | P1 | `with-defaults` 能力与 `default` 属性；`NetconfBaseServiceBaseTest.java:47-48` |
| `ietf-netconf-nmda` | `2019-01-07` | RFC 8526 | P1 | `get-data`/`edit-data`；`NetconfNmdaBaseServiceImpl.java:59-63`、`NetconfBaseServiceBaseTest.java:51-52` |
| `ietf-datastores` | `2018-02-14` | RFC 8342 | P1 | NMDA datastore 标识（running/operational 等）；`NetconfNmdaBaseServiceImpl.java` 导入 `rev180214` |
| `ietf-origin` | `2018-02-14` | RFC 8342 | P1 | NMDA origin 标识；`NetconfNmdaBaseServiceImpl.java` 导入 `rev180214` |
| `notifications`（`urn:ietf:params:xml:ns:netconf:notification:1.0`） | `2008-07-14` | RFC 5277 | P1（若通知为 P0 则同步 P0） | NETCONF notification 信封/`create-subscription`；`sampleConfigSingleNode.json:39`、`ControllerConfigUtils.java:67-68` |
| `ietf-netconf-notifications` | `2012-02-06` | RFC 6470 | P1 | 标准会话/配置变更通知；`sampleConfigSingleNode.json:42`、`ControllerConfigUtils.java:69-70` |
| `ietf-subscribed-notifications` | `2019-09-09` | RFC 8639 | P2 | 动态订阅；`sampleConfigSingleNode.json`（`usedBy RESTCONF`）与 `ControllerConfigUtils.java:73-74` 已有；Netty 版 README 标注支持 |
| `ietf-yang-push` | `2019-09-09`（按 RFC 8641） | RFC 8641 | P2 | YANG Push；lighty 仓库未引用（`grep ietf-yang-push` 无命中），可选 |
| `ietf-netconf-acm` | `2012-02-22` | RFC 8341 | P2 | 访问控制；lighty 仓库未作为默认模型加载，可选 |
| `ietf-yang-schema-mount` | `2019-01-14` | RFC 8528 | P2 | schema mount；lighty 仓库未引用，可选 |

**打包建议顺序**：先落地 P0 集合（yang-types、inet-types、interfaces、iana-if-type、netconf、netconf-monitoring、yang-library、restconf），再补 P1（ip、restconf-monitoring、yang-patch、metadata、with-defaults、nmda、datastores、origin、notifications、netconf-notifications）。若实现 NMDA，必须同时打包 `ietf-netconf-nmda` + `ietf-datastores` + `ietf-origin`，否则引用不完整。

**关于 ODL 内部模型**：lighty 默认模型集还包含 `network-topology`、`yang-ext`、`netconf-node-topology`、`netconf-keystore`、`cluster-admin` 等 ODL 专有模型（见 `ControllerConfigUtils.java:48-66`、`NetconfConfigUtils.java:41-56`、`sampleConfigSingleNode.json:28-35`）。Go 重写若不对标 ODL 拓扑/集群能力，**不应**把它们当作协议必选项；仅保留与拓扑/挂载点业务相关的自有模型即可，且要明确这些是应用模型而非 NETCONF/RESTCONF 标准要求。

### 4.3 自编 example 模型建议（`example-system`）

建议新增一个独立示例模块并在测试中启用（命名示例：`example-system@2026-12-25.yang`，namespace `urn:example:yang:example-system`，prefix `exsys`，`yang-version 1.1`），覆盖所有关键语言构造；另配两个伴生模块以覆盖 deviation/extension，避免污染主模型：

| 构造 | 示例用法 | 测试目的 | 级别 |
|---|---|---|---|
| `typedef` | `hostname`（string，length 1..63，pattern）、`port-number`（uint16，range 1..65535）、`address-union`（union） | 类型链/限制/default/units 解析 | P0 |
| `grouping`/`uses` + `refine` | `grouping interface-common`（`name`、`mtu`、`enabled`）；在 list 内 `uses interface-common { refine mtu { default 1500; } }`；在 rpc input 内复用 | uses 展开、refine 生效、grouping 不可寻址 | P0 |
| `container`（含 `presence`） | `container system { presence "enable system"; ... }` | presence 语义、路径路由 | P0 |
| `list`（key/unique/min/max/ordered-by） | `list interface { key "name"; unique "address"; min-elements 0; max-elements 16; ordered-by user; ... }` | key 路由/编码、unique/数量/顺序校验（完整语义 P1） | P0（完整校验 P1） |
| `leaf`/`leaf-list` | `leaf hostname`、`leaf-list dns-server`（ordered-by user）、`leaf-list default`（1.1） | 叶子编码、leaf-list 默认值（P1） | P0/P1 |
| `choice`/`case` | `choice address-family { case ipv4 { ... } case ipv6 { ... } }`，另设 short-case 与 `default`（P1） | 互斥、case 不落线格式、默认 case | P0/P1 |
| `identity`/`identityref` | `identity interface-type` + `ethernet`/`loopback`；`leaf type { type identityref { base interface-type; } }` | identity 继承、XML/JSON 限定名 | P0 |
| `enumeration`、`bits`、`boolean`、`empty`、`decimal64`、`binary` | `admin-state`、`capabilities`（bits）、`enabled`、`degraded`（empty）、`ratio`（decimal64 fraction-digits 2）、`payload` | 内置类型与边界 | P0 |
| `union` | `leaf address { type union { type inet:ipv4-address; type inet:ipv6-address; type string; } }` | union 成员匹配与编码 | P0 |
| `leafref` | `leaf parent { type leafref { path "/exsys:system/exsys:interface/exsys:name"; require-instance true; } }`；另设 `require-instance false` 示例（P1） | 路径解析、实例存在校验、删除联动 | P0/P1 |
| `instance-identifier` | `leaf endpoint { type instance-identifier; }` | 路径编码与校验 | P0 |
| `augment`（相对 + 绝对） | 同模块相对 augment `/system/interface` 增加 `container qos`；或独立 `example-augment` 模块做绝对 augment，新增节点使用 augment 模块命名空间 | 增补位置/命名空间/路径 | P0 |
| `rpc`（input/output） | `rpc reset-interface { input { leaf name { type leafref {...} } } output { leaf result { type string; } } }` | RPC 调用、JSON/XML 输入输出 | P0 |
| `action` | `action ping` 定义在 `interface` list 内，含 input/output | action 寻址与调用（RESTCONF/NETCONF） | P1 |
| `notification` | `notification interface-state-change { leaf name {...} leaf admin-state {...} leaf event-time { type yang:date-and-time; } }` | 订阅与事件结构 | P0（若通知 P0） |
| `must`/`when` | `must "mtu >= 68"`（基础 XPath）；`when "../enabled = 'true'"` | 约束校验与错误路径 | P1 |
| `feature`/`if-feature` | `feature qos;` + `if-feature qos` 保护 qos 子树 | 能力开关效果 | P1 |
| `anydata`/`anyxml` | `anydata opaque;`（及独立 anyxml 示例） | 任意内容往返 | P1 |
| `deviation`（伴生 `example-deviations`） | `deviation "/exsys:system/exsys:interface/exsys:mtu" { deviate not-supported; }`、另一节点 `deviate replace` range、`deviate add` default、`deviate delete` must | deviation 四类语义与 yang-library 反映 | P1/P2 |
| `extension`（伴生 `example-ext`） | `extension tag { argument name; }`；在 example-system 中挂 `ext:tag "demo"`；另加未知 extension 语句验证容忍 | 未知容忍、已知解析、元数据 | P0（容忍）/P1（解析）/P2（语义） |
| 子模块 `include`（P1） | 将 typedef/grouping 放入 `example-system-types` 子模块并通过 `include` 引用 | 子模块作用域 | P1 |

**参考可比性**：仓库自带的 3 个模型只覆盖了部分构造——`test-models` 有 grouping/uses、choice/case、list、rpc（`test-models@2018-01-19.yang:23-60,70-124`）；`toaster` 有 identity/identityref、typedef、enumeration、rpc、notification（`toaster@2009-11-20.yang:24-59,61-73,126-198`）；`example-data-center` 有 yang-version 1.1 与 action（`example-data-center@2018-08-07.yang:2,22-57`）。**augment、leafref、union、deviation、extension、anydata 在参考仓库的 3 个模型中均未出现**（`grep` 上述关键字仅命中 action/grouping/uses/choice/case/identity/typedef 等），因此自编 example 是验证这些 P0/P1 能力的必要补充。

---

## 5. 黑盒验收测试清单

> 以下验收均应以真实协议客户端/服务端驱动（真实 SSH/NETCONF 会话、真实 HTTP 请求、真实 YANG 模型加载），不得只测内部函数或 mock 编解码。每条用例需固定输入、断言响应/状态/错误体/数据后状态；涉及可选能力的用例应在 capability 协商为开启时执行，未开启时验证拒绝行为。

### 5.1 核心必测（P0）

#### A. YANG 解析、schema 与校验

| ID | 场景 | 输入/操作 | 期望 |
|---|---|---|---|
| Y-01 | 全量模型加载 | 加载 §4 P0 模型 + `example-system` + 依赖闭包 | 成功；无未解析 import；`module-set-id` 稳定；重复加载结果一致 |
| Y-02 | 模型错误处理 | 缺依赖、错误 `revision-date`、非法 YANG 语法、悬空 augment/leafref 路径 | 启动失败/加载失败；错误包含模块名、路径/行号（可定位） |
| Y-03 | grouping/uses/refine | 编译并读取 schema；通过 RESTCONF/NETCONF 访问展开节点 | 展开节点存在；grouping 名不能作为路径；refine 默认值/约束生效 |
| Y-04 | augment | 加载绝对/相对 augment 模型；读写增补节点 | 增补节点出现在目标下；XML 使用增补模块 namespace；JSON 使用增补模块限定名 |
| Y-05 | choice/case | 提供 case1、case2、同时提供两个 case、空 choice | 单 case 通过；双 case 被拒；case 名不出现在输出路径/线格式；默认 case（若 P1）符合预期 |
| Y-06 | identity/identityref | 赋值 base/derived/未知 identity；XML 与 JSON 各一次 | 合法值往返一致；未知值报 `invalid-value`；抽象 base 不可作值 |
| Y-07 | leafref | 合法引用、悬空引用、跨模块引用、list key 上的 leafref、删除被引用项、`require-instance false`（P1） | 合法成功；悬空/删除后悬空在事务提交前被拒并带 `error-path`；P1 行为符合 |
| Y-08 | union | 逐一提供各成员样本、非法值、嵌套 union/typedef | 各成员通过；非法值报 `invalid-value`；编码保持语义 |
| Y-09 | typedef | 限制链、继承 default/units、循环定义、局部 typedef | 正确解析/拒绝；局部 typedef 不泄漏到外层 |
| Y-10 | 内置类型与约束 | 边界值、超 range、pattern 不匹配、decimal64 精度、bits/enumeration 非法值、empty 编码 | 合法通过；非法值 `invalid-value`；JSON/XML 表示符合 RFC 7951/7950 |
| Y-11 | deviation（P1） | 加载 `example-deviations`：not-supported/replace/add/delete | 被删节点不存在；替换/新增约束生效；yang-library 的 deviation 列表含该模块 |
| Y-12 | extension | 加载含未知 extension 的模型；加载含 `example-ext` 的模型 | 未知 extension 不导致失败；已知 extension 可解析/保留（P1） |
| Y-13 | feature/must/when（P1） | 开关 feature、违反 must/when | 关闭 feature 节点不可见/不可访问；违规返回正确错误与路径 |
| Y-14 | 1.0/1.1 混合 | 同时加载 `ietf-*`（1.0）与 `example-system`（1.1） | 成功；1.0 禁止的语句按版本拒绝 |

#### B. NETCONF 服务端/客户端（按角色执行对应端）

| ID | 场景 | 输入/操作 | 期望 |
|---|---|---|---|
| N-01 | 连接与 hello | SSH 建连，双向 hello | 能力列表正确；session-id 分配；message-id 回传；未 hello 前不收 RPC |
| N-02 | 分帧 | 同一会话分别用 EOM、chunked；多 chunk、大消息、UTF-8 非 ASCII | 消息完整还原；边界长度正确；不串包/不截断 |
| N-03 | get / get-config | 无 filter、subtree filter（容器/列表 key/空叶/内容匹配）、source=running/candidate | get 返回配置+状态；get-config 仅配置；filter 精确命中；无数据返回 `<data/>` |
| N-04 | edit-config 基本操作 | merge/replace/create/delete；default-operation merge/replace/none；`nc:operation` 属性 | 数据后状态符合语义；create 已存在 `data-exists`；delete 不存在 `data-missing`；replace 清空未提供子项 |
| N-05 | edit-config 错误选项 | `error-option=stop-on-error`、`continue-on-error`、`rollback-on-error`，构造部分失败 | 三种选项行为符合 RFC 6241；rollback-on-error 后数据与操作前一致或报 `rollback-failed` |
| N-06 | 锁与并发 | 会话 A lock running；会话 B edit/lock；A unlock；A 断连 | B 写/锁报 `lock-denied`（带 A 的 session-id）；A 解锁后 B 可写；断连自动释放锁 |
| N-07 | copy-config / delete-config | running→candidate/startup；candidate→running；delete startup；delete running | 目标数据原子替换；delete running 被拒；非法目标/不存在源按规范报错 |
| N-08 | candidate + commit/discard（P1） | 编辑 candidate、commit、discard-changes、双会话隔离 | candidate 编辑不影响 running；commit 原子生效；discard 恢复；另一会话看到一致状态 |
| N-09 | confirmed-commit（P1） | `commit confirmed` 并等待超时；`cancel-commit`；`persist`/`persist-id` | 超时自动回滚；cancel 立即回滚；persist 跨会话行为符合 RFC 6241 |
| N-10 | validate（P1） | 合法/非法 candidate；非法配置包含 leafref/must/range 错误 | 合法成功；非法拒绝且不改变数据；`error-path` 指向问题节点 |
| N-11 | rpc 调用 | 调用 `example-system` RPC；未知 RPC；缺少必填 input | 合法返回 output；未知 `operation-not-supported`；缺参 `missing-element`/`invalid-value` |
| N-12 | action（P1） | 在容器/list 节点调用 action | 输入/输出正确；action 不持久化数据；路径不存在报错 |
| N-13 | 错误模型 | 构造 malformed XML、未知 namespace/element、invalid-value、missing-element、bad-element | 返回 `rpc-error`，含 type/tag/severity/message/path/info；会话保持可用（除非 malformed 需关闭） |
| N-14 | 会话管理 | close-session；kill-session 其他会话；非法 session-id | 正常释放资源/锁/订阅；kill 后目标会话断开；非法 id 报 `invalid-value`/`access-denied` |
| N-15 | 通知与订阅（P0 基线） | create-subscription（NETCONF stream）；触发 example notification（edit-config 或内部事件）；带 filter；stop/关闭 | 收到 `<notification>`，含 `eventTime` 与事件负载；filter 生效；关闭会话后不再收到；无订阅不收到 |
| N-16 | replay（P1） | create-subscription 带 startTime/stopTime；触发多条事件 | 按时间重放；结束发 `replayComplete`；无历史时行为明确 |
| N-17 | get-schema（P1） | identifier/version/format=yang|yin；未知模块/版本；非法 format | 返回精确 YANG/YIN 文本；未知模块 `data-missing`；非法 format `invalid-value`；与 `netconf-state/schemas` 一致 |
| N-18 | yang-library / 状态 | get `ietf-yang-library`/`netconf-state`；对比已加载模块 | 模块名/revision/feature/deviation/namespace 完整；module-set-id 与 RESTCONF 一致 |
| N-19 | NMDA（P1） | get-data（datastore、filter、config-filter、max-depth、origin-filter、with-origin）；edit-data | 返回/写入符合 RFC 8526；origin 元数据（若支持）存在且正确 |
| N-20 | 多会话并发 | 两客户端同时执行 get/edit/rpc/订阅 | 无串话；message-id 隔离；锁与事务原子性正确 |

#### C. RESTCONF

| ID | 场景 | 输入/操作 | 期望 |
|---|---|---|---|
| R-01 | 发现与根 | `GET /.well-known/host-meta`、`GET /restconf`（若有）、`GET /restconf/data` | 发现响应指向正确根；200；content-type 正确 |
| R-02 | GET 数据 | 顶层容器、嵌套、list key、leaf-list、`content=config/nonconfig/all`、`depth`、`fields`、`filter` | 各路径返回正确结构与字段；过滤/深度/字段生效；不存在路径 404 `data-missing` |
| R-03 | POST 创建与调用 | 向 list/容器 POST 子资源；POST `/operations/{rpc}`；POST action；重复创建 | 创建 201 + `Location`；RPC/action 200 + output；重复 409 `data-exists`；输入非法 400 |
| R-04 | PUT 创建/替换 | 对不存在/已存在目标 PUT；URL key 与 body 不一致；PUT leaf-list | 新建 201、替换 204；不一致 400；替换语义（未提供子项清除或按规范）正确 |
| R-05 | PATCH merge | `application/yang-data+json` PATCH 容器/列表项 | 仅合并指定内容；未指定字段保留；200/204；不存在目标 404 |
| R-06 | PATCH YANG Patch（P1） | RFC 8072 patch（replace/create/delete；含失败 edit） | 成功响应 `yang-patch-status ok`；失败原子回滚并返回 `errors`/`edit-status`；patch-id 回传 |
| R-07 | DELETE | 删除叶子/列表项/容器；删除不存在资源 | 204；后状态正确；不存在 404 `data-missing` |
| R-08 | content negotiation | Accept/Content-Type 分别为 JSON/XML；不支持类型；不可接受 Accept | 正确编码/解析；415；406；错误体编码与 Accept 一致 |
| R-09 | 编码往返 | JSON 与 XML 表示同一 `example-system` 数据；含 identityref、leaf-list、empty、anydata、module 前缀 | 读写往返语义一致；JSON 遵循 RFC 7951；XML 遵循 RFC 7950 |
| R-10 | 错误模型 | invalid-value、data-exists、data-missing、access-denied、operation-not-supported、malformed body | HTTP 状态与 `error-tag` 按 §3.5 映射；错误体含 error-type/tag/message/path；请求后服务可用 |
| R-11 | yang-library / monitoring | GET `ietf-yang-library:yang-library` 或 `modules-state`；GET `ietf-restconf-monitoring:restconf-state` | 模块清单与 NETCONF 一致；capabilities/streams 列出正确 |
| R-12 | 认证（若启用） | 正确凭据、错误凭据、无凭据访问受保护路径 | 200 / 401 / 401（或 403）；与 AAA 配置一致（对照 lighty `CommunityAAARestconfAppTest.java:60-63`） |
| R-13 | 事件 SSE（若通知 P0/P1） | GET `/restconf/streams`、SSE 连接、触发事件、断开 | 事件格式与 `eventTime` 正确；断开清理订阅；无订阅不收 |
| R-14 | 动作与 RPC 一致性 | 同一 action/RPC 分别通过 RESTCONF 与 NETCONF 调用 | 输出一致；失败错误映射各自协议正确（对照 lighty actions 测试的输入/输出格式 `RestconfActionsAppTest.java:30-36`） |

#### D. 示例模型端到端与数据完整性

| ID | 场景 | 操作 | 期望 |
|---|---|---|---|
| X-01 | 跨协议读写 | RESTCONF PUT/POST 写入 `example-system`，NETCONF `<get-config>` 读取；反向再写 | 双向看到同一数据；XML/JSON 等价 |
| X-02 | 校验与原子性 | 构造违反 mandatory/unique/leafref/range/must 的 RESTCONF PATCH 与 NETCONF edit-config | 两协议均拒绝；数据不被部分修改；`error-path` 可定位 |
| X-03 | 重启持久化（若 datastore 持久化/startup） | 写入后重启，读取 running；startup 流程（P1） | 数据保持/恢复符合设计；module-set-id 与 schema 一致 |
| X-04 | 示例全构造烟测 | 对 example 的每种 P0 构造（grouping、augment、choice、identity、leafref、union、typedef、rpc、notification）构造用例 | 全部通过；未知/非法输入被明确拒绝而非静默忽略 |
| X-05 | 模型清单元数据 | 查询 yang-library 与 get-schema / schema 下载（若 P1） | 模型 revision/sha256/来源清单一致；无悬空依赖 |

### 5.2 可选项验收（P1/P2）

| ID | 能力 | 验收要点 |
|---|---|---|
| O-01 | candidate/confirmed-commit/startup 全覆盖（P1） | 含超时、取消、持久化、多会话与重启恢复；未声明能力时正确拒绝 |
| O-02 | validate 与 test-option（P1） | 跨节点约束、错误路径、test-only 不落数据 |
| O-03 | with-defaults（P1） | RFC 6243 各模式在 NETCONF 与 RESTCONF 表现一致；`default` 属性编码正确 |
| O-04 | get-schema + netconf-state（P1） | YANG/YIN、版本、未知模块、会话/统计信息；与模型清单一致 |
| O-05 | NMDA get-data/edit-data（P1） | origin-filter/negated/with-origin/config-filter/max-depth；operational 只读 |
| O-06 | YANG Patch（P1） | 多 edit 原子性；create 冲突；delete 缺失；错误结构 |
| O-07 | RESTCONF 查询增强（P1） | depth/fields/filter/with-defaults 组合；边界与非法语法 |
| O-08 | 认证/授权（P1–P2） | Basic/Token、401/403、路径级授权；与 NETCONF 会话鉴权一致（若共用） |
| O-09 | RFC 8639/8650 动态订阅（P2） | establish/modify/delete/kill；会话绑定；数据变更流（对照 lighty Netty README 流程） |
| O-10 | YANG Push（P2） | 周期/按需推送、编码、订阅生命周期 |
| O-11 | call-home（P2） | 设备反向连接、SSH 认证/指纹、重连、mount 状态（对照 `NetconfCallhomePlugin.java:38-60`） |
| O-12 | NETCONF over TLS（P2） | 证书校验、握手、与 SSH 能力一致 |
| O-13 | YANG schema mount（P2） | 挂载点模型解析/数据隔离（RFC 8528） |
| O-14 | YIN 输入（P2） | 与 YANG 等价加载 |
| O-15 | 完整 XPath filter/must/when（P2） | axes/函数全覆盖、性能与错误路径 |
| O-16 | ETag/If-Match（P2，若实现并发控制） | 条件更新成功/412 冲突语义明确 |
| O-17 | URL capability / schema 下载（P2） | 受限协议、路径穿越防护（目录/文件白名单） |
| O-18 | 多 base identity、`require-instance false`、`leaf-list default`、`choice default`（P1） | 各 YANG 1.1 增量语义正反用例 |
| O-19 | anydata/anyxml、ordered-by user insert/point（P1/P2） | 任意内容往返；插入位置正确 |

### 5.3 边界、健壮性与非功能验收

- **大消息/流控**：超过配置上限的 NETCONF 消息与 RESTCONF body 返回 `too-big`/413（或明确上限）；chunked 分片跨边界不丢字节；SSE 慢客户端/背压不阻塞主服务。
- **畸形输入**：非法 XML/JSON、非法 namespace、错误 chunk 长度、非法 URL 编码、超长 list key、控制字符；全部返回规范错误且进程不崩溃（可用 fuzz/属性测试补充）。
- **并发与一致性**：多 NETCONF 会话、多 HTTP 请求同时编辑同一节点；锁/事务原子性；订阅事件与 RPC 竞态；无数据竞争/死锁（可用 `-race` 测试）。
- **重启/恢复**：若实现持久化或 startup，验证进程重启后的数据、锁清理、订阅清理与模型一致性。
- **安全**：SSH 主机密钥/用户认证、TLS、Basic 认证、请求体大小限制、XML 实体扩展（XXE）防护、路径/URL 注入防护。
- **性能基线**（可作为 Go 重写目标度量，非 RFC 正确性）：NETCONF/RESTCONF QPS、启动时间、YANG 解析时间、内存/二进制大小；需固定模型集合与测试数据后测量。

---

## 6. 建议实现里程碑（可直接转实现清单）

| 里程碑 | 内容 | 交付/验收 |
|---|---|---|
| M0 YANG 核心 | 词法/语法、模块图、import/include/revision、typedef、grouping/uses/refine、container/leaf/leaf-list/list、choice/case、identity、leafref、union、augment、rpc/notification、内置类型与约束、unknown extension 容忍；schema 树与 QName/路径 API | 通过 Y-01~Y-14 的 P0 项及模型加载错误处理 |
| M1 编码与数据层 | XML（RFC 7950）与 JSON（RFC 7951）编解码；数据树/类型化值；running datastore 与事务；锁；校验引擎（leafref/unique/must/when/range/pattern/mandatory/default）；错误路径模型 | Y-03~Y-10、N-03~N-07、R-02~R-09、X-01/X-02 的 P0 项 |
| M2 NETCONF 服务端（若角色需要） | SSH 传输、EOM+chunked、hello/capability、get/get-config/edit-config/copy-config/delete-config/lock/unlock、rpc/close/kill、错误模型、通知/订阅（NETCONF stream） | N-01~N-16 的 P0 项 |
| M3 RESTCONF 服务端 | HTTP 路由与发现、GET/POST/PUT/PATCH/DELETE、JSON/XML 内容协商、查询参数（content/depth/fields/filter）、错误映射、RPC/action、yang-library、SSE；认证中间件接口 | R-01~R-14 的 P0 项 |
| M4 模型与示例 | 打包 §4 P0 模型 + revision 清单；`example-system`/`example-ext`/`example-deviations`；模型 manifest 与 sha256 | X-04/X-05、Y-01 |
| M5 P1 能力 | candidate/commit/discard/confirmed-commit/startup、validate、with-defaults、get-schema、NMDA、yang-patch、depth/fields/filter、YIN 可选、deviation 完整、action | O-01~O-07、Y-11、N-17~N-19、R-06 |
| M6 P2 扩展 | RFC 8639/8650、YANG Push、call-home、TLS、schema mount、完整 XPath、ETag、ACM 等 | O-09~O-17 |

---

## 7. 证据索引（lighty 源码阅读；均未运行验证）

| 结论 | 证据（路径:行号） |
|---|---|
| 依赖版本（yangtools 15.1.5、netconf 11.0.2、ietf 2.0.6、mdsal 16.0.6、odlparent 14.3.7） | `reference/lighty/lighty-core/dependency-versions/pom.xml:28-95` |
| NETCONF 南向为客户端服务，支持操作 get/get-config/edit-config/copy-config/delete-config/lock/unlock，close-session/kill-session 由 SBP 负责 | `reference/lighty/lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/NetconfBaseService.java:24-38` |
| NETCONF 操作实现细节（含 delete-config 拒绝 running、lock/unlock、validate 构造） | `.../NetconfBaseServiceImpl.java:51-135`、`.../util/NetconfUtils.java:19,169-172` |
| NMDA get-data/edit-data 参数与实现 | `.../NetconfNmdaBaseServiceImpl.java:59-82,95-112`；测试 `NetconfNmdaBaseServiceTest.java:60-180` |
| NETCONF 拓扑/Call Home 模型集合 | `.../util/NetconfConfigUtils.java:41-56`；`NetconfCallhomePlugin.java:38-60` |
| 未发现 candidate/startup/commit/discard/get-schema 实现 | 本次 `grep` 输出（§0.3）；`NetconfBaseService.java:26-28` 仅说明 close-session/kill-session 不在此服务 |
| RESTCONF 默认配置（127.0.0.1、8888、context path `restconf`） | `reference/lighty/lighty-modules/lighty-restconf-nb-community/src/main/java/io/lighty/modules/northbound/restconf/community/impl/config/RestConfConfiguration.java:37-39` |
| RESTCONF 所需模型（yang-library、restconf、restconf-monitoring、sal-remote、yang-patch、device-notification） | `.../util/RestConfConfigUtils.java:35-48`；Netty 同 `NettyRestConfUtils.java:61-73` |
| RESTCONF 服务端组装（RPC、订阅、MdsalRestconfServer、RFC 8639 RPC） | `.../CommunityRestConf.java:31-41,100-174`；Netty：`NettyRestConf.java:89-133`（默认 `ErrorTagMapping.RFC8040`、`MessageEncoding.JSON`，见 `:124-125`） |
| RESTCONF 发现端点使用 host-meta 类 | `.../root/resource/discovery/RootFoundApplication.java:16-32` |
| Lighty 测试覆盖：operations、content=config/nonconfig、POST 拓扑数据 | `reference/lighty/lighty-examples/lighty-community-restconf-netconf-app/src/test/java/io/lighty/examples/restconfapp/tests/RestconfAppTest.java:49-64` |
| Lighty 示例 action 调用 RESTCONF 路径与 JSON 输入/输出 | `.../lighty-community-restconf-actions-app/src/test/java/io/lighty/examples/actionsapp/RestconfActionsAppTest.java:30-36,89-103` |
| Lighty YANG Patch replace 测试 | `reference/lighty/lighty-modules/lighty-restconf-nb-community/src/test/java/io/lighty/modules/northbound/restconf/community/impl/tests/YangPatchTest.java:53-75` |
| Lighty AAA 401 与 modules-state 访问 | `.../lighty-community-aaa-restconf-app/src/test/java/io/lighty/examples/aaarestconfapp/CommunityAAARestconfAppTest.java:28,60-63` |
| Lighty Netty 版声明 RFC 8639/8650 动态订阅、SSE、会话绑定 | `reference/lighty/lighty-examples/lighty-community-netty-restconf-app/README.md:9-13`（其后为订阅示例） |
| 参考模型构造：`example-data-center`（yang 1.1、action）、`test-models`（grouping/uses、choice/case、list、rpc）、`toaster`（identity/identityref、typedef、enumeration、rpc、notification） | `reference/lighty/lighty-models/test/example-data-center/src/main/yang/example-data-center@2018-08-07.yang:2,17-57`；`.../lighty-test-models/src/main/yang/test-models@2018-01-19.yang:1-124`；`.../lighty-toaster/src/main/yang/toaster@2009-11-20.yang:1-198` |
| 仓库仅 3 个 YANG 文件；标准模型由构件提供 | `find reference/lighty -name '*.yang'`（3 行）；`lighty-models/README.md`（模型作为 Maven 构件/外部目录说明） |
| 默认控制器模型集合（含 iana-if-type 2023-01-26、ietf-interfaces 2018-02-20、ietf-yang-types/inet-types 2013-07-15、network-topology、notifications 2008-07-14、ietf-netconf-notifications 2012-02-06、ietf-subscribed-notifications 2019-09-09 等） | `reference/lighty/lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/util/ControllerConfigUtils.java:41-74` |
| 样例配置模型清单（含 restconf/restconf-monitoring 2017-01-26、yang-library 2019-01-04、ietf-netconf 2011-06-01、ietf-netconf-notifications 2012-02-06 等） | `reference/lighty/lighty-examples/lighty-community-restconf-netconf-app/src/main/assembly/resources/sampleConfigSingleNode.json:24-48` |

**未运行/未验证事项**：
- 未运行 Maven 构建、单元测试或集成测试；未实际启动 lighty 控制器/应用；因此上述行为未做运行时复核。
- 未在 lighty 仓库找到 `get-schema`、candidate/confirmed-commit/startup/commit/discard 的实现，也未找到标准 YANG 源文件；结论基于源码/POM/grep。
- `ietf-ip`、`ietf-yang-push`、`ietf-netconf-acm`、`ietf-yang-schema-mount`、YANG Push/call-home/TLS 相关结论来自 RFC 与需求，未在 lighty 源码中发现对应引用（除 call-home 插件外）。
- RFC 能力 URI 的具体字符串、各 RFC 精确章节号与错误状态映射需以实现时对照 RFC 原文逐条核对；本文给出的是范围与验收清单，不是 RFC 逐字转录。
