# lighty.io 25 架构地图与 Go 重写语义依据

> 调研对象：`/root/netconf/reference/lighty`（只读），版本 `25.0.0-SNAPSHOT`（`pom.xml:14`），对应 OpenDaylight `2026-09 Manganese`（`README.md:11`、`AGENTS.md:17`）。
> 调研方法：静态阅读 README/docs/pom/源码/测试；**未执行** `mvn clean install`、IT 测试或任何运行期基准（环境中未构建该仓库）。性能数据一节区分“厂商口径”与“仓库内示例日志”。以下路径除特别注明外均相对 `/root/netconf/reference/lighty`。

---

## 1. lighty 是什么、复用了什么、为什么没有 OSGi

### 1.1 定位

lighty.io 是 PANTHEON.tech 基于 OpenDaylight（ODL）核心组件封装的 **Java SDN 开发 SDK / 运行时**，运行在纯 Java SE 环境中，不需要 Karaf/OSGi 容器（`README.md:2-5`）。它不是一个从零实现的协议栈，而是把 ODL 的 MD-SAL、Controller、yangtools、Clustering 以及 NETCONF/RESTCONF 等插件**以普通 Maven 库的方式重新装配**，再提供一套模块生命周期和配置 API（`README.md:13-16`、`README.md:41-50`）。

面向 Go 重写的关键判断：**lighty 自身的代码量很小，大量行为语义来自复用的 ODL 库**。因此“重写 lighty”实际上是在重写一整套轻量 MD-SAL + YANG 运行时 + RESTCONF/NETCONF 协议栈。

### 1.2 实际复用的 ODL 组件（按模块）

| lighty 模块 | 复用的 ODL/第三方组件（证据） | 作用 |
|---|---|---|
| `lighty-controller`（核心） | `mdsal-binding-api`、`mdsal-dom-broker`、`mdsal-binding-dom-adapter`、`mdsal-eos-*`、`mdsal-singleton-impl`、`sal-distributed-datastore`、`sal-remoterpc-connector`（`lighty-core/lighty-controller/pom.xml:101,106,115,145,150,154,159,182,186`）；yangtools `yang-parser-rfc7950` 等（`pom.xml:202`）；Pekko Actor System；`restconf-server-jaxrs` 也在核心 pom 中（`pom.xml:246`） | MD-SAL 数据树/RPC/通知、分布式 datastore、Schema Context、Binding↔DOM 编解码、集群单例/EOS |
| `lighty-restconf-nb-community` | `restconf-nb`、`restconf-server-mdsal`、`rfc8639-impl`、`sal-remote-impl`、Jersey/Jetty、`aaa.web servlet-jersey2`（`lighty-modules/lighty-restconf-nb-community/pom.xml:36,55,71,75,79,83`） | RESTCONF RFC 8040 + XML/JSON + SSE/订阅 + YANG Patch，跑在 Jetty/JAX-RS 上 |
| `lighty-restconf-netty-nb-community` | `restconf-server`、`restconf-server-mdsal`、`sal-remote-impl`、`rfc8639-impl`（`lighty-modules/lighty-restconf-netty-nb-community/pom.xml:38,42,50,54`） | 同一套 MdsalRestconfServer 语义，改用 Netty 原生 HTTP 传输，支持 RFC 8639/8650 动态订阅 |
| `lighty-netconf-sb` | `netconf-topology-impl`、`netconf-topology-singleton`、`callhome-provider`、`netconf-client-mdsal`、`rfc6241`/`rfc8526`、`aaa-encrypt-service-impl`（`lighty-modules/lighty-netconf-sb/pom.xml:38,42,46,50,58,62,66,70`） | NETCONF SSH 客户端、topology-netconf 挂载、mount point、call home、凭据加密、NMDA |
| `lighty-aaa` | `aaa-shiro`、`aaa-encrypt-service-impl`、`aaa-password-service-impl`（`lighty-modules/lighty-aaa-aggregator/lighty-aaa/pom.xml:39,43,47`）；Netty 路径还用 H2 IDM（`lighty-modules/lighty-restconf-netty-nb-community/src/main/java/io/lighty/modules/northbound/netty/restconf/community/impl/util/NettyRestConfUtils.java:26,101`） | HTTP Basic 认证、用户/角色、Shiro Web 过滤、密码哈希（SHA-512/20000，`lighty-modules/lighty-restconf-netty-nb-community/src/main/java/io/lighty/modules/northbound/netty/restconf/community/impl/util/NettyRestConfUtils.java:99`） |
| `lighty-jetty-server` | Jetty HTTP/HTTPS/HTTP2 封装（`lighty-modules/lighty-jetty-server/src/main/java/io/lighty/server/LightyJettyServerProvider.java:27-42`） | RESTCONF/AAA/OpenAPI 共用 Web 容器 |
| `lighty-openapi` | ODL `restconf-openapi`/`restconf-openapi-jaxrs`（`lighty-modules/lighty-openapi/pom.xml:42,46`） | 由全局 schema context 生成 OpenAPI 文档 |
| `lighty-gnmi-sb`（可选） | ODL `gnmi-connector`、`gnmi-sb`、`topology-model`、`yang-storage-model`（`lighty-modules/lighty-gnmi/lighty-gnmi-sb/pom.xml:34,38,42,46`） | gNMI 南向（仅 Capabilities/Get/Set、JSON_IETF，`lighty-modules/lighty-gnmi/lighty-gnmi-sb/README.md:83-93`） |
| `lighty-bgp`（可选） | ODL BGPCEP（`lighty-modules/lighty-bgp/README.md:1-3`） | BGP 路由反射/策略 |
| 模型工程 | `yang-maven-plugin 15.1.5` + `binding-codegen`（`lighty-core/lighty-binding-parent/pom.xml:51-67`） | 由 `.yang` 生成 Java binding；`lighty-models/README.md:38-40` 明确裸 YANG 文件需生成 binding 才能在 Java 中类型安全使用 |

注意：**仓库内没有 SNMP、OpenFlow、PCEP 或独立 AAA-LDAP 模块**；可选协议模块是 gNMI 与 BGP。OpenFlow/SNMP 若出现在其他 ODL 发行版中，lighty 仓库本身未提供对应模块（按 `lighty-modules/pom.xml:23-34` 的模块清单核对）。

### 1.3 去掉 OSGi/Karaf 的关键设计

1. **Java SE 主程序 + 普通依赖**：应用通过 Maven BOM（`lighty-bom`）引入 lighty 库，自己写 `main`（`lighty-examples/README.md:11-30`）。没有 Karaf feature/OSGi bundle 部署。
2. **`LightyModule` 生命周期替代 BundleActivator/Blueprint**：ODL 迁移指南明确说 Bundle Activator 和 Blueprint 在 lighty 中不可用，每个逻辑组件实现 `LightyModule` 的 `start()/shutdown()`，或继承 `AbstractLightyModule` 只写 `initProcedure()/stopProcedure()`（`docs/ODL-migration-guide.md:17-20`、`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/api/LightyModule.java:22-44`、`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/api/AbstractLightyModule.java:58-118`）。启动由应用代码显式编排，顺序是：加载配置 → 启动 LightyController → 启动南向插件 → 启动北向插件 → 启动应用代码（`docs/lighty.io-controller-startup-sequence.svg` 文本标签；`docs/ODL-migration-guide.md:52-54`）。
3. **显式构造与依赖注入**：`LightyControllerBuilder.from(config).build()`，再通过 `LightyServices` 暴露 `DataBroker`、`DOMDataBroker`、`DOMRpcService`、`DOMNotificationService`、`DOMMountPointService`、`DOMSchemaService` 等（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/api/LightyServices.java:58-106`、`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/LightyControllerBuilder.java:22-63`）。北向/南向模块通过构造函数或 `RestConfConfigUtils.getRestConfConfiguration(config, services)`、`NetconfConfigUtils.injectServicesToTopologyConfig(...)` 注入这些服务（`lighty-examples/lighty-community-restconf-netconf-app/src/main/java/io/lighty/examples/restconfapp/Main.java:136-179`）。
4. **配置与模型注册显式化**：控制器配置来自 JSON（`controller/restconf/netconf/aaa/lighty-server/...`）或代码；YANG 模型必须通过 `Set<YangModuleInfo>` 或 JSON 的 `schemaServiceConfig.topLevelModels` 注册（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/util/ControllerConfigUtils.java:176-188`、`lighty-core/lighty-controller/README.md:75-100`、`lighty-models/README.md:70-108`）。Java 侧用 `ServiceLoader<YangModelBindingProvider>` 从 classpath 发现模型并解析依赖闭包（`lighty-core/lighty-common/src/main/java/io/lighty/core/common/models/YangModuleUtils.java:39-40,87-92`）。
5. **但集群/分布式 datastore 没有去掉**：`LightyControllerImpl.initProcedure()` 仍启动 Pekko actor system（`pekko.remote.artery` 默认端口 2550，`lighty-resources/singlenode-configuration/src/main/resources/singlenode/pekko-default.conf:8-14`）、Pekko Management（8558，`pekko-default.conf:3-7`）和 ODL `DistributedDataStoreFactory`（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/LightyControllerImpl.java:241-303`）。所谓“单节点”也是启动一个 Pekko 集群（seed-nodes `member-1`，`pekko-default.conf:17-26`）。Go 重写时可把这里替换为内嵌 KV/事务存储，而不必保留 actor 模型。

6. **DI 扩展可选**：Spring（`LightyCoreSpringConfiguration`）与 Guice（`LightyControllerModule`）只是薄适配层，把 `LightyServices` 注册成 Bean（`lighty-core/lighty-controller-spring-di/README.md:9-30`、`lighty-core/lighty-controller-guice-di/README.md:15-40`；SpringBoot 示例 `lighty-examples/lighty-controller-springboot-netconf-app/src/main/java/io/lighty/examples/springboot/config/LightyConfiguration.java:40-108`）。

---

## 2. 开发者典型使用方式与最核心用户可见能力

### 2.1 典型嵌入 SDK 流程

控制器最小嵌入：

```java
ControllerConfiguration cfg = ControllerConfigUtils.getDefaultSingleNodeConfiguration(models);
LightyController ctl = new LightyControllerBuilder().from(cfg).build();
ctl.start().get(timeout, SECONDS);       // 失败返回 false
LightyServices svc = ctl.getServices();  // 取 DataBroker / DOMRpcService / mount point 等
```

证据：`lighty-core/lighty-controller/README.md:17-33`、`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/LightyControllerBuilder.java:37-63`、`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/api/LightyModule.java:27-44`。

北向 RESTCONF + 南向 NETCONF 示例应用把三者按固定顺序拉起（`lighty-examples/lighty-community-restconf-netconf-app/src/main/java/io/lighty/examples/restconfapp/Main.java:136-179`）：
1. `LightyControllerBuilder` → `start()`；
2. `LightyJettyServerProvider` + `CommunityRestConfBuilder.from(RestConfConfigUtils.getRestConfConfiguration(...)).withLightyServer(...)` → `start()`；
3. `OpenApiLighty` → `start()`；
4. `NetconfConfigUtils.injectServicesToTopologyConfig(...)` + `NetconfTopologyPluginBuilder` → `start()`。

### 2.2 JUnit / 集成测试方式

- 测试直接把完整控制器（含 RESTCONF/NETCONF）起在同一个 JVM 里，不需要外部 Karaf/OSGi（`README.md:69-77`、`lighty-modules/integration-tests/src/test/java/io/lighty/modules/southbound/netconf/tests/LightyTestUtils.java:38-88`）。
- 示例：`RestconfAppTest` 启动 `Main`，POST 一个 `topology-netconf` 节点，再 GET `restconf/operations`、`restconf/data/network-topology:network-topology?content=config|nonconfig` 断言 200（`lighty-examples/lighty-community-restconf-netconf-app/src/test/java/io/lighty/examples/restconfapp/tests/RestconfAppTest.java:34-95`）。
- Netty 版本额外断言鉴权：正确凭据 200、错误凭据 401（`lighty-examples/lighty-community-netty-restconf-app/src/test/java/io/lighty/examples/nettyrestconfapp/tests/RestconfAppTest.java:78-86`）。
- NETCONF 挂载测试通过 Binding `DataBroker` 直接向 CONFIGURATION datastore 写 `network-topology/topology=topology-netconf/node=device1`（`lighty-modules/integration-tests/src/test/java/io/lighty/modules/southbound/netconf/tests/TopologyPluginsTest.java:98-127`）。
- IT 端口约定：需空闲 8080、8888、8185、2550（`README.md:73`）；连接请求超时在测试工具里是 30s（`lighty-modules/integration-tests/src/test/java/io/lighty/modules/southbound/netconf/tests/LightyTestUtils.java:32,56`），模块默认启动超时 60s（示例配置 `lighty-examples/lighty-community-restconf-netconf-app/src/main/assembly/resources/sampleConfigSingleNode.json:2-4`）。

### 2.3 RESTCONF / NETCONF 服务与配置方式

- **RESTCONF 服务**：默认监听 `127.0.0.1:8888`，context path `/restconf`（`lighty-modules/lighty-restconf-nb-community/src/main/java/io/lighty/modules/northbound/restconf/community/impl/config/RestConfConfiguration.java:25-27`、`lighty-modules/lighty-restconf-nb-community/src/main/resources/restConfConfig.json:2-6`）。常用 URL：`GET /restconf/operations`、`GET /restconf/data/network-topology:network-topology?content=config|nonconfig`（`lighty-examples/lighty-community-restconf-netconf-app/README.md:44-53`）。OpenAPI UI 在 `http://localhost:8888/openapi/explorer/index.html`（`README.md:55-61`；代码路径 `lighty-modules/lighty-openapi/src/main/java/io/lighty/openapi/OpenApiLighty.java:41,70-82`）。
- **NETCONF 服务**：向 CONFIG datastore 的 `network-topology/topology=topology-netconf/node=<id>` 写入节点（augmentation `netconf-node-topology:netconf-node`，字段 host、port、credentials、tcp-only、keepalive-delay、schemaless 等）即触发到设备的 SSH 连接并注册 mount point（`lighty-modules/lighty-netconf-sb/README.md:11-18`、`lighty-modules/integration-tests/src/test/java/io/lighty/modules/southbound/netconf/tests/TopologyPluginsTest.java:100-127`、`lighty-applications/lighty-rnc-app-aggregator/README.md:155-170`）。mount point 暴露 `DOMRpcService`、`DOMDataBroker`、`DOMNotificationService`（`lighty-modules/lighty-netconf-sb/README.md:14-18`）。设备侧反向连接用 call home，默认端口 4334（`lighty-modules/lighty-netconf-sb/README.md:28-35`、`lighty-modules/lighty-jetty-server/src/main/java/io/lighty/server/config/LightyServerConfig.java:24`）。
- **配置方式**：一个 JSON 文件按顶层 key 分段：`modules`、`controller`、`restconf`、`netconf`、`aaa`、`lighty-server`（`lighty-examples/lighty-community-restconf-netconf-app/src/main/assembly/resources/sampleConfigSingleNode.json:1-75`、`lighty-modules/lighty-netconf-sb/src/main/resources/sampleConfigSingleNode.json`、`lighty-applications/lighty-rnc-app-aggregator/lighty-rnc-app-helm/helm/lighty-rnc-app-helm/templates/configmaps.yaml:7-100`）。控制器主配置还引用 `configuration/initial/module-shards.conf`、`configuration/initial/modules.conf`、`singlenode/pekko-default.conf`、`singlenode/factory-pekko.conf`（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/config/ControllerConfiguration.java:35-41,205-206`、`lighty-resources/singlenode-configuration/src/main/resources/configuration/initial/module-shards.conf`、`lighty-resources/singlenode-configuration/src/main/resources/singlenode/pekko-default.conf`）。也支持 Java API 直接构造配置、加载 classpath JSON（`lighty-core/lighty-controller/README.md:47-74`）。
- **启动初始数据**：`initialConfigData.pathToInitDataFile` + `format=json|xml`（`lighty-core/lighty-controller/README.md:75-88`、`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/config/ControllerConfiguration.java:68-92`）。

### 2.4 最核心的 8 个用户可见能力

| # | 用户可见能力 | 说明与证据 |
|---|---|---|
| 1 | 可嵌入式控制器（embedded / standalone） | 一个 JVM 内的 `LightyController` + `LightyServices`，可选 Spring/Guice 注入；可独立运行或嵌入业务应用（`README.md:13-16`、`lighty-examples/README.md:1-6`、`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/api/LightyServices.java:47-106`） |
| 2 | YANG 模型/全局 Schema Context | YANG 1.0/1.1；模型打包为 Maven artifact，生成 Java binding，启动时注册顶层模型并解析依赖（`lighty-models/README.md:1-3,37-40,70-108`、`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/util/ControllerConfigUtils.java:41-72`） |
| 3 | MD-SAL datastore + 事务 + RPC/Action/Notification | CONFIG 与 OPERATIONAL 两棵树，Binding `DataBroker` / DOM `DOMDataBroker` 读写事务，`DOMRpcService`/`RpcProviderService`、`DOMNotificationService`、`ActionService`/`ActionProviderService`、`DOMMountPointService`（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/api/LightyServices.java:58-106`、`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/LightyControllerImpl.java:297-350`）；Action 示例见 `lighty-examples/lighty-community-restconf-actions-app/README.md:1-35` |
| 4 | RESTCONF 北向接口（RFC 8040） | `/restconf/data`、`/restconf/operations`、`content=config|nonconfig`、JSON/XML、YANG Patch（RFC 8072）、SSE 通知/订阅（`lighty-modules/lighty-restconf-nb-community/README.md:1-5`、`lighty-modules/lighty-restconf-nb-community/src/main/java/io/lighty/modules/northbound/restconf/community/impl/util/RestConfConfigUtils.java:35-52`、`lighty-modules/lighty-restconf-nb-community/src/main/java/io/lighty/modules/northbound/restconf/community/impl/util/RestConfConfigUtils.java:174-176`、`lighty-modules/lighty-restconf-nb-community/src/main/java/io/lighty/modules/northbound/restconf/community/impl/CommunityRestConf.java:118-168`） |
| 5 | NETCONF 南向与设备挂载 | 写 topology 即连设备；mount point 提供 RPC/数据/通知；base 操作 get/get-config/edit-config/copy-config/delete-config/lock/unlock + NMDA；call home；凭据加密（`lighty-modules/lighty-netconf-sb/README.md:11-35`、`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/NetconfBaseService.java:26`、`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/NetconfTopologyPlugin.java:54-73`） |
| 6 | 可选 AAA（认证/授权/加密/用户管理） | Shiro Basic Auth；默认用户名/密码 `admin/admin`（可配置）；H2 用户库；`/auth/v1/users` 等 REST（`lighty-modules/lighty-aaa-aggregator/lighty-aaa/src/main/java/io/lighty/aaa/config/AAAConfiguration.java:23,29-30`、`lighty-modules/lighty-restconf-netty-nb-community/src/main/java/io/lighty/modules/northbound/netty/restconf/community/impl/util/NettyRestConfUtils.java:91-112`、`lighty-modules/integration-tests-aaa/src/test/java/io/lighty/modules/aaa/tests/AAATestIT.java:33-75`） |
| 7 | OpenAPI 文档与 Explorer | 自动从 schema context 生成 `/openapi/api/v3/...`，Explorer 静态页 `/openapi/explorer/index.html`（`lighty-modules/lighty-openapi/src/main/java/io/lighty/openapi/OpenApiLighty.java:41,65-82`、`lighty-modules/lighty-openapi/src/test/java/io/lighty/openapi/OpenApiLightyRFC8040Test.java:19-48`） |
| 8 | 可选集群/HA 与多节点部署 | ODL 分布式 datastore + Pekko 集群 + Kubernetes clustering handler；NETCONF clustered topology；Helm chart 支持 3 节点集群（`lighty-core/lighty-clustering/src/main/java/io/lighty/core/cluster/kubernetes/KubernetesClusteringHandlerImpl.java`、`lighty-modules/lighty-netconf-sb/README.md:20-26`、`lighty-applications/lighty-rnc-app-aggregator/lighty-rnc-app-helm/helm/lighty-rnc-app-helm/values.yaml:47-66`） |

附加但非核心：gNMI 南向（单独模块，只支持 Capabilities/Get/Set 与 JSON_IETF，`lighty-modules/lighty-gnmi/lighty-gnmi-sb/README.md:83-93`）、BGP（`lighty-modules/lighty-bgp/README.md`）、SpringBoot 示例中的 jCasbin 权限（`lighty-examples/lighty-controller-springboot-netconf-app/README.md:26-38`）。

---

## 3. MVP 建议：必须保留 vs 可选/可砍

按“用 Go 从零重写一个可与 lighty 等价的轻量 SDN 控制器”排序。与原问题提到的 gNMI/OpenFlow/SNMP/AAA/clustering/ODL 生态兼容逐项对应：

| 判定 | 能力 | 理由 |
|---|---|---|
| **MVP 必须** | 控制器核心：YANG 解析/Schema Context + CONFIG/OPERATIONAL 两棵 datastore + 事务提交/回滚 + RPC/Notification + mount point 抽象 | 所有北南向模块都依赖这套服务；没有它 RESTCONF/NETCONF 无法实现（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/api/LightyServices.java:58-106`、`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/LightyControllerImpl.java:265-350`） |
| **MVP 必须** | RESTCONF 北向：RFC 8040 data/operations、JSON/XML、`content=config/nonconfig`、YANG Patch、SSE/通知订阅（至少 NETCONF stream + data-change 订阅） | 主要用户接口；示例/测试/文档均围绕 `/restconf`（`lighty-examples/lighty-community-restconf-netconf-app/README.md:44-61`、`lighty-modules/lighty-restconf-nb-community/src/main/java/io/lighty/modules/northbound/restconf/community/impl/util/RestConfConfigUtils.java:35-52`、`lighty-examples/lighty-community-netty-restconf-app/README.md:49-182`） |
| **MVP 必须** | NETCONF 南向：topology-netconf 驱动、SSH 连接与重连、mount point、get/get-config/edit-config/copy-config/delete-config/lock/unlock、凭据加密、keepalive、TLS/SSH 认证、NMDA | lighty 的核心卖点之一；RC 场景的核心路径（`lighty-modules/lighty-netconf-sb/README.md:11-35`、`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/NetconfBaseService.java:26`） |
| **MVP 必须** | 配置与生命周期：JSON 配置、启动 5 步顺序、`initialConfigData`、失败返回 false 的启动语义、优雅关闭、日志级别配置 | 运维/嵌入契约（`lighty-core/lighty-controller/README.md:75-100`、`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/api/AbstractLightyModule.java:91-160`、`lighty-examples/lighty-community-restconf-netconf-app/src/main/java/io/lighty/examples/restconfapp/Main.java:136-179`） |
| **MVP 必须** | 模型装载机制：从内置/外部 YANG 目录/文件加载模型及依赖闭包；不依赖 Java binding 生成器 | Java 版用 `yang-maven-plugin`，Go 版应直接解析 `.yang`/内置模型并生成运行时 schema（`lighty-models/README.md:38-40`、`lighty-core/lighty-common/src/main/java/io/lighty/core/common/models/YangModuleUtils.java:39-40,87-92`） |
| **MVP 必须** | 可嵌入 Go SDK + 独立二进制 + 基本观测（health/ready、日志、统计） | 对齐 `LightyController` 可嵌入/独立运行两种形态（`AGENTS.md:29-33`） |
| **MVP 建议保留（可简化）** | 最小 AAA：HTTP Basic 认证 + 单用户/配置用户（管理员）；密码哈希与凭据加密密钥管理 | Netty RESTCONF 强制 AAA（`lighty-examples/lighty-community-netty-restconf-app/README.md:16,19-22`、`lighty-examples/lighty-community-netty-restconf-app/src/main/java/io/lighty/examples/nettyrestconfapp/Main.java:105-108`）；但完整 Shiro/H2 用户 RBAC 可后置 |
| **MVP 建议保留（可后置）** | Call home（设备主动连控制器，默认 4334） | 独立插件，可与 topology 插件并存（`lighty-modules/lighty-netconf-sb/README.md:28-35`）；若目标场景只有控制器主动连设备，可二期 |
| **可选 / 二期** | OpenAPI 文档与 Explorer | 纯文档增强，依赖 schema context；若 Go side 已有 OpenAPI 生成可较容易提供（`lighty-modules/lighty-openapi/src/main/java/io/lighty/openapi/OpenApiLighty.java:41-82`） |
| **可选 / 二期** | 完整 AAA RBAC、`/auth/v1/users` 用户管理、证书管理（BouncyCastle/AAA cert） | 与业务强绑定，lighty 中也是可选开关（`lighty-applications/lighty-rnc-app-aggregator/lighty-rnc-module/src/main/java/io/lighty/applications/rnc/module/RncLightyModule.java:80-83,176-178`）；默认 `enableAAA=false`（`lighty-modules/lighty-aaa-aggregator/lighty-aaa/src/main/java/io/lighty/aaa/config/AAAConfiguration.java:23`） |
| **可选 / 二期** | NETCONF clustered topology（主备选举/主节点代管连接） | 只在多节点部署需要；单机场景无意义（`lighty-modules/lighty-netconf-sb/README.md:20-26`、`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/NetconfClusteredTopologyPlugin.java`） |
| **可选 / 可砍（除非明确需求）** | 多节点集群/HA（Pekko 集群 + 分布式 datastore + Kubernetes 发现） | 单机 MVP 用单进程事务存储即可；集群是 lighty 的 ODL 继承能力而非核心协议能力（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/LightyControllerImpl.java:241-303`、`lighty-core/lighty-clustering/src/main/java/io/lighty/core/cluster/kubernetes/KubernetesClusteringHandlerImpl.java`；Helm 资源需 4Gi limit，`values.yaml:91-97`） |
| **可砍** | gNMI 南向 | 独立模块、仅部分 RPC、JSON_IETF 限制多；不符合“NETCONF/RESTCONF 核心”（`lighty-modules/lighty-gnmi/lighty-gnmi-sb/README.md:83-93`） |
| **可砍** | BGP/BGPCEP | 独立可选模块（`lighty-modules/lighty-bgp/README.md`） |
| **可砍** | SNMP / OpenFlow / PCEP | 本仓库未包含这些模块，lighty 25 的 `lighty-modules` 清单中不存在（`lighty-modules/pom.xml:23-34`）；无需为 MVP 承担 |
| **可砍** | OSGi/Karaf/ODL 生态兼容（Java binding、Pekko、ODL feature 名、OSGi bundle/Blueprint、JMX 1099、Java DI 扩展） | 重写目标就是去 Java/OSGi/ODL 依赖；保留协议与数据语义即可（`README.md:13-16`、`docs/ODL-migration-guide.md:17-20`） |

**MVP 边界建议**：MVP = 控制器核心 + RESTCONF（RFC 8040/8072 + 通知/订阅）+ NETCONF（topology/mount/base ops/NMDA/callhome 可选）+ JSON/启动初始数据配置 + 最小认证 + 内置 YANG 模型库。AAA 完整版、OpenAPI、集群、gNMI/BGP 留作可插拔插件。

---

## 4. 对 Go 重写最有价值的语义细节

### 4.1 Datastore 模型

- **两个逻辑存储**：`LogicalDatastoreType.CONFIGURATION` 与 `OPERATIONAL`；核心在 `LightyControllerImpl` 中分别创建 `configDatastore`、`operDatastore`，再组成 `ConcurrentDOMDataBroker`（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/LightyControllerImpl.java:297-305,468-476`）。
- **持久化差异**：OPERATIONAL 默认 `persistent(false)`（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/util/DatastoreConfigurationUtils.java:94-99`）；CONFIG 默认沿用 `DatastoreContext` 默认值，可由 JSON 的 `configurationDatastoreContext.persistent` 覆写（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/util/DatastoreConfigurationUtils.java:44-45`、`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/config/ControllerConfiguration.java:35-41`）。
- **分片/存储命名**：默认 shard 为 `default`、`topology`、`inventory`（`lighty-resources/singlenode-configuration/src/main/resources/configuration/initial/module-shards.conf:25-58`）；`module` 分片策略把一个 YANG 模块的 config/oper 各放一个 shard（`modules.conf:10-24`）。Go 重写可以按模块/路径分区，或先做单文件事务存储再按需分片。
- **事务语义**：通过 `DOMDataBroker.newWriteOnlyTransaction()` 提交 `put/merge/delete`，提交返回未来；有 `maxDataBrokerFutureCallbackPoolSize=10`、`queue=1000` 的回调执行器和 `DurationStatisticsTracker` 提交统计（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/LightyControllerImpl.java:468-476`、`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/config/ControllerConfiguration.java:36-37`、`DatastoreConfigurationUtils`）。通知路由队列默认 65536（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/config/ControllerConfiguration.java:132`、`lighty-examples/lighty-community-restconf-netconf-app/src/main/assembly/resources/sampleConfigSingleNode.json:13-18`）。
- **初始配置数据语义（重要矛盾）**：README 宣称启动导入是 `merge`（会保留已有数据，`lighty-core/lighty-controller/README.md:77-79`），但实现 `lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/LightyControllerImpl.java:358-360` 调用 `importConfigDataFile(..., true)`，`override=true` 在 `lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/util/FileToDatastoreUtils.java:115-118` 走的是 `put`（覆盖），不是 `merge`。同时 README 说导入失败则 `start()` 返回 false（`README.md:88-89`），代码确实捕获异常返回 false（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/LightyControllerImpl.java:356-369`）。**Go 重写需明确选择 put 还是 merge，并在文档/测试中固定语义**。
- **导入格式**：支持 JSON/XML；JSON 需要 parent identifier；XML 顶层要求 `<data xmlns="urn:ietf:params:xml:ns:netconf:base:1.0">` 包裹；仅顶层节点；提交超时 20s（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/util/FileToDatastoreUtils.java:44-108`）。
- **模型上下文**：`ModuleInfoSnapshotResolver` + `DefaultYangParserFactory` + `FixedDOMSchemaService`，Binding↔DOM codec 动态生成（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/LightyControllerImpl.java:265-295`）；模型来自显式 `Set<YangModuleInfo>`，YANG 模型自身可通过 `importedModules` 递归补齐（`lighty-core/lighty-common/src/main/java/io/lighty/core/common/models/YangModuleUtils.java:71-92`）。

### 4.2 RESTCONF 行为

- **入口与传输**：
  - legacy：Jetty/JAX-RS，`CommunityRestConf` 用 `MdsalRestconfServer` + `JaxRsEndpoint`（`lighty-modules/lighty-restconf-nb-community/src/main/java/io/lighty/modules/northbound/restconf/community/impl/CommunityRestConf.java:100-168`）；默认 `ErrorTagMapping.RFC8040`、`PrettyPrintParam.FALSE`、`MAXIMUM_FRAGMENT_LENGTH=0`、`HEARTBEAT_INTERVAL=10000`（`lighty-modules/lighty-restconf-nb-community/src/main/java/io/lighty/modules/northbound/restconf/community/impl/util/RestConfConfigUtils.java:50-52,174-176`）。
  - native：Netty，`NettyRestConf` 用 `SimpleNettyEndpoint` + `AAAShiroPrincipalService`；配置 `ErrorTagMapping.RFC8040`、`PrettyPrintParam.TRUE`、`MessageEncoding.JSON`、订阅/分块参数（`lighty-modules/lighty-restconf-netty-nb-community/src/main/java/io/lighty/modules/northbound/netty/restconf/community/impl/NettyRestConf.java:119-127`）；支持 RFC 8639/8650 动态订阅，而 Jetty/JAX-RS 栈不支持（`lighty-examples/lighty-community-netty-restconf-app/README.md:9-16`）。
  - 端口默认 8888，context `/restconf`（`lighty-modules/lighty-restconf-nb-community/src/main/java/io/lighty/modules/northbound/restconf/community/impl/config/RestConfConfiguration.java:25-27`、`lighty-modules/lighty-restconf-nb-community/src/main/resources/restConfConfig.json:1-7`）。
- **数据路径**：`/restconf/data`；`?content=config` 返回配置数据、`?content=nonconfig` 返回状态数据（`lighty-examples/lighty-community-netty-restconf-app/src/test/java/io/lighty/examples/nettyrestconfapp/tests/RestconfAppTest.java:66-75`、`lighty-examples/lighty-community-netty-restconf-app/README.md:68-75`）。操作路径 `/restconf/operations`，RPC 调用即 POST（示例 `establish-subscription`、`upload-yang-model` 等）。
- **JSON 编码细节**：顶层必须是模块限定名，如 `"network-topology:node"`，不是裸 `"node"`；否则 400 `malformed-message`（`lighty-examples/lighty-community-netty-restconf-app/README.md:174-175`）；对具体 list 实例 URI 应使用 PUT 而非 POST（`README.md:176-177`）。
- **YANG Patch（RFC 8072）**：`ietf-yang-patch` 在 RESTCONF 模型集（`lighty-modules/lighty-restconf-nb-community/src/main/java/io/lighty/modules/northbound/restconf/community/impl/util/RestConfConfigUtils.java:42`）；测试验证 `PatchEntity` replace 写回 CONFIG datastore（`YangPatchTest`、`lighty-modules/lighty-restconf-netty-nb-community/src/test/java/io/lighty/modules/northbound/netty/restconf/community/impl/tests/YangPatchTest.java:49-100`）。
- **通知/订阅**：
  - `ietf-subscribed-notifications` + `sal-remote` data-change-event-subscription；RFC 8639 establish/modify/delete/kill + SSE `text/event-stream`（`lighty-examples/lighty-community-netty-restconf-app/README.md:49-182`、`lighty-modules/lighty-restconf-nb-community/src/main/java/io/lighty/modules/northbound/restconf/community/impl/CommunityRestConf.java:118-156`）。
  - 语义：`modify-subscription`/`delete-subscription` 必须复用建立订阅的同一条连接（会话亲和）；`kill-subscription` 可跨会话；`encoding` 是 identityref（JSON 用 `ietf-subscribed-notifications:encode-json`）；`created/updated` 事件带完整 `data`，`deleted` 无 `data`；订阅路径不匹配表现为静默而非错误（`README.md:73-77,91-172`）。
  - 数据变更订阅可先 POST `sal-remote:create-data-change-event-subscription` 得到 stream-name，再用 RFC 8639 establish（`README.md:92-123`）。
- **校验/错误映射**：RESTCONF 使用 RFC 8040 error tag 映射（`ErrorTagMapping.RFC8040`）；无认证返回 401（`lighty-examples/lighty-community-netty-restconf-app/src/test/java/io/lighty/examples/nettyrestconfapp/tests/RestconfAppTest.java:78-85`）；消费非法配置/文件抛 `ConfigurationException`（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/util/ControllerConfigUtils.java:93-103`）。
- **OpenAPI**：`/openapi/api/v3/single`、`/openapi/api/v3/<module>(<revision>)`、`/openapi/api/v3/mounts/1`（`lighty-modules/lighty-openapi/src/test/java/io/lighty/openapi/OpenApiLightyRFC8040Test.java:19-47`）；只从 schema context 与 mount point 生成文档（`lighty-modules/lighty-openapi/src/main/java/io/lighty/openapi/OpenApiLighty.java:65-82`）。

### 4.3 NETCONF 行为

- **连接模型**：topology 监听 CONFIG datastore 的 `network-topology/topology/topology-netconf/`（`lighty-modules/lighty-netconf-sb/README.md:12-18`）；写入 node 后建立 SSH 连接并注册 mount point，提供 `DOMRpcService`/`DOMDataBroker`/`DOMNotificationService`。测试写入字段含 host、port、credentials（plaintext login-password-unencrypted 或 keystore）、`reconnect-on-changed-schema`、`tcp-only`（`lighty-modules/integration-tests/src/test/java/io/lighty/modules/southbound/netconf/tests/TopologyPluginsTest.java:100-127`）；其余常见字段 `keepalive-delay`、`schemaless`（`lighty-applications/lighty-rnc-app-aggregator/README.md:155-170`、`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/NetconfCallhomePlugin.java:169`）。
- **Base RPC 范围**：`NetconfBaseService` 明确列出 get、get-config、edit-config、copy-config、delete-config、lock、unlock；close-session/kill-session 由 SBP 自己管理，不暴露（`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/NetconfBaseService.java:26-28`）。`delete-config` 禁止删除 running datastore（`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/NetconfBaseServiceImpl.java:103-106`）；`edit-config` 支持 per-node operation、default-operation、`rollback-on-error`（`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/util/NetconfUtils.java:84-127`、`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/NetconfBaseServiceImpl.java:77-95`）。NMDA 另有 `NetconfNmdaBaseService`（`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/NetconfSBPlugin.java:28-38`）。
- **Call home**：设备主动连入，默认端口 4334；控制器侧通过 `odl-netconf-callhome-server.yang` 配置设备公钥与凭据；可和任一 topology 插件并用（`lighty-modules/lighty-netconf-sb/README.md:28-35`）。默认参数：连接超时 10s、最大连接 64、keepalive 120s、请求超时 60s、指数退避 2s→1800s、倍率 1.5、抖动 0.1（`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/NetconfCallhomePlugin.java:119-156`）。测试验证启动后 4334 可 TCP 连接（`lighty-modules/integration-tests/src/test/java/io/lighty/modules/southbound/netconf/tests/CallhomePluginTest.java:50-60`）。
- **凭据/密钥**：默认用 AAA `AAAEncryptionServiceImpl`，PBKDF2WithHmacSHA1、AES/GCM/NoPadding、128 位密钥与 128 位 tag（`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/util/NetconfConfigUtils.java:148-156`）；注意默认 key `V1S1ED4OMeEh` 是示例值，Go 重写不应照搬（`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/util/NetconfConfigUtils.java:151`）。
- **Clustered topology**：一个 cluster member 被选为 master 建 SSH 连接，slave 经 master 转发；两个 topology 插件不能同时运行（`lighty-modules/lighty-netconf-sb/README.md:20-26`、`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/NetconfClusteredTopologyPlugin.java`）。
- **错误**：设备 RPC 结果通过 `DOMRpcResult.errors()` 返回，读取 helper 在 errors 非空时抛 `IllegalArgumentException`（`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/util/NetconfUtils.java:68-77`）；其余错误细节由 ODL netconf client 映射，本仓库未定义独立错误码表。

### 4.4 YANG 处理范围

- 声称支持 YANG 1.0（RFC 6020）和 YANG 1.1（RFC 7950）（`lighty-models/README.md:1-3`）；实际解析全部委托给 yangtools（`DefaultYangParserFactory`，`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/LightyControllerImpl.java:265-274`、`lighty-core/lighty-controller/pom.xml:202`）。
- 仓库模型示例覆盖：grouping、container、leaf、、list/key、choice/case、enumeration（`lighty-models/test/lighty-test-models/src/main/yang/test-models@2018-01-19.yang`）；RPC 的 input/output；Actions（`lighty-examples/lighty-community-restconf-actions-app/README.md:1-60`）；augment（NETCONF node augmentation，`lighty-modules/integration-tests/src/test/java/io/lighty/modules/southbound/netconf/tests/TopologyPluginsTest.java:113-118`）；identityref（RESTCONF 订阅 encoding，`lighty-examples/lighty-community-netty-restconf-app/README.md:180`）；`ietf-yang-library`（模型发现，`lighty-modules/lighty-restconf-nb-community/src/main/java/io/lighty/modules/northbound/restconf/community/impl/util/RestConfConfigUtils.java:36`）；`ietf-yang-patch`、`ietf-subscribed-notifications`、`sal-remote`。
- **Go 侧需自行决定**：是否实现完整 RFC 7950/6020（含 `deviation`、`feature`/`if-feature`、`when`/`must`、`leafref` 校验、`unique`、`config false` 强制、`augment` 与跨模块依赖解析等）。lighty 依赖 yangtools，仓库里没有“范围清单”；从使用面看，至少要覆盖上述示例中的构造 + 模型导入/修订/命名空间/依赖闭包 + `identityref`/`choice`/`list key`/`augment`/`rpc`/`action`/`notification`。**不要低估 YANG 校验器的成本**：若只做语法/结构解析，语义校验与 `deviation/leafref` 需明确取舍。

### 4.5 错误模型与生命周期语义

- **启动失败用返回值/未来表达**：`LightyModule.start()` 返回 `ListenableFuture<Boolean>`；`LightyControllerImpl.initProcedure()` 在 initial data 导入失败等场景 `return false`（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/api/LightyModule.java:27`、`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/LightyControllerImpl.java:356-369`）；示例在 `false` 时抛 `ModuleStartupException` 并 shutdown（`lighty-examples/lighty-community-restconf-netconf-app/src/main/java/io/lighty/examples/restconfapp/Main.java:139-179`）。模块调用方应设置超时（默认 60s，`lighty-examples/lighty-community-restconf-netconf-app/src/main/assembly/resources/sampleConfigSingleNode.json:2-4`）。
- **配置解析错误**：使用 `ConfigurationException`（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/util/ControllerConfigUtils.java:93-103`、`lighty-modules/lighty-restconf-nb-community/src/main/java/io/lighty/modules/northbound/restconf/community/impl/util/RestConfConfigUtils.java:64-79`）；JSON 缺失段时回退默认配置并告警（如 `controller` 缺失 `lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/util/ControllerConfigUtils.java:110-114`、`restconf` 缺失 `lighty-modules/lighty-restconf-nb-community/src/main/java/io/lighty/modules/northbound/restconf/community/impl/util/RestConfConfigUtils.java:73-76`）。
- **模块关闭**：`AbstractLightyModule.shutdown()` 同步保护、可指定超时；关闭顺序由应用控制（示例先 NETCONF→RESTCONF→OpenAPI→Controller，`lighty-examples/lighty-community-restconf-netconf-app/src/main/java/io/lighty/examples/restconfapp/Main.java:186-195`）；控制器关闭时停止 yang-library writer、cluster singleton/EOS、datastore、RPC/通知路由、释放 Pekko 端口（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/LightyControllerImpl.java:391-454`）。
- **RESTCONF 错误**：RFC 8040 错误 tag；JSON 顶层未限定的 400 `malformed-message`（`lighty-examples/lighty-community-netty-restconf-app/README.md:174-175`）；AAA 错误凭据 401（`lighty-examples/lighty-community-netty-restconf-app/src/test/java/io/lighty/examples/nettyrestconfapp/tests/RestconfAppTest.java:82-85`）。
- **NETCONF 错误**：`DOMRpcResult.errors()` 透传设备错误；helper 对错误结果直接抛异常（`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/util/NetconfUtils.java:68-77`）；参数前置校验用 `Preconditions`（如 `deleteConfig` 不能删 running，`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/NetconfBaseServiceImpl.java:103-106`）。

### 4.6 其它与 Go 重写相关的运行语义

- **端口**：RESTCONF/HTTP 8888（可配）、Pekko remoting 2550、Pekko management HTTP 8558（`pekko-default.conf:3-14`）、NETCONF callhome 4334、JMX 1099（`lighty-examples/README.md:59-80`）。Go 版需定义自己的端口/配置映射（无需照搬 Pekko/JMX）。
- **日志**：log4j2，JMX 默认开启以支持运行时调日志级别，`-Dlog4j2.disable.jmx=true` 关闭（`AGENTS.md:44-49`、`lighty-examples/README.md:59-120`）。Go 版可用信号/HTTP 管理端点替代。
- **并发/背压**：通知路由队列深度、datastore 回调池/队列、模块启动超时、RESTCONF SSE 长连接、NETCONF 每设备并发 RPC 限制（callhome 默认 0 = 不限制，`lighty-modules/lighty-netconf-sb/src/main/java/io/lighty/modules/southbound/netconf/impl/NetconfCallhomePlugin.java:158-161`）。Go 重写应显式设计每设备串行化/限流与通知队列丢弃/阻塞策略。
- **数据库目录/恢复**：`./data` 临时目录（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/util/DatastoreConfigurationUtils.java:22,94-99`）、`./clustered-datastore-restore` 恢复目录（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/config/ControllerConfiguration.java:35`）；Go 版需定义单机持久化路径与恢复/快照语义（`lighty-core/lighty-controller/src/main/java/io/lighty/core/controller/impl/util/DatastoreConfigurationUtils.java:31-55` 中 snapshot/journal 参数是 ODL 侧概念，可简化）。

---

## 5. 性能数据（仅记录来源与口径）

### 5.1 仓库内声称

| 声称 | 出处 | 性质 |
|---|---|---|
| “Improved Speed: Improved memory management & speed” | `README.md:15` | 产品特性列表的口号，**无数字、无测试方法**，厂商营销口径 |
| “IT tests are comparable with single-feature tests in ODL/Karaf environment - but much faster” | `README.md:71` | 定性比较，**无测量数据**，厂商口径 |
| 示例日志 `RNC lighty.io application started in 5989.108ms` | `lighty-applications/lighty-rnc-app-aggregator/README.md:44,121` | 文档中的示例日志（含完整 RNC + RESTCONF + NETCONF 启动），不是基准测试，也不代表当前版本 |
| Helm 默认资源 requests 512Mi / limits 4Gi memory、cpu 0.5/1 | `lighty-applications/lighty-rnc-app-aggregator/lighty-rnc-app-helm/helm/lighty-rnc-app-helm/values.yaml:91-97` | 部署模板默认值，**不是实测内存占用** |

### 5.2 厂商公开用例页

`README.md:26` 链接的 `https://lighty.io/netconf-performance-test/` 于 2026-12-25 抓取时 301 跳转到 `http://lighty.io/use-cases/netconf-testing.html`（PANTHEON.tech 的厂商营销页，自报数据）。页面声称：

- 控制器启动约 **2s**（原话：“lighty.io starts in ~2s vs minutes for ODL”）。
- 完整关闭约 **0.08s**（“~0.08s Full shutdown”）。
- 整个测试运行 **< 12s**（“Total test run under 12 seconds”），同页单测耗时示例 `~0.3s`、`~0.1s`、`~0.6s`（累加约 3.08s，与“~12s”存在未解释的差异）。
- 硬件/环境：Intel i7-4810MQ、16 GB DDR3、JDK 8、Ubuntu 18.04；三个层级（RESTCONF client + lighty controller + 两个 NETCONF simulator）在同一 JVM，同一 `@BeforeClass` 启动；RESTCONF 端口 8888。
- **未报告**：吞吐、RESTCONF/NETCONF 延迟、堆/内存占用、重复次数、预热、统计方法、独立第三方验证。

**结论**：官方/仓库**没有独立的、可复现的性能基准**。现有数字均为厂商自报（且硬件/年代偏旧，JDK 8 vs 当前 JDK 21`README.md:57`）。Go 重写若以“超级优化”为目标，应自己建立可复现基准：冷启动时间、RESTCONF GET/PUT 吞吐与 p99、YANG 模型加载耗时/内存、NETCONF 建连与 mount 延迟、万级模型/设备下的 RSS；不要直接引用上述“~2s / ~12s”作为目标或对比基线。

---

## 6. 给 Go 重写的优先实现清单

1. **YANG 模型运行时**：YANG 1.0/1.1 解析、import/revision/namespace、依赖闭包、augment、grouping/uses、choice/case、list key、rpc/action/notification、identityref；内置 IETF/common 模型 + 目录/内嵌模型加载。
2. **双 datastore + 事务引擎**：CONFIG/OPERATIONAL，put/merge/delete、原子提交与回滚、事务回调与提交指标、初始数据导入（明确 put 或 merge 语义）、按模块/路径分片可选。
3. **RESTCONF 服务端**：RFC 8040 data/operations、JSON(RFC 7951)/XML、content=config/nonconfig、RFC 8072 YANG Patch、RFC 8040 错误模型、SSE 通知、RFC 8639/8650 动态订阅与 sal-remote data-change 订阅、HTTP Basic。
4. **NETCONF 南向**：topology-netconf 监听、SSH/NETCONF client（base 1.0/1.1、candidate/running、lock/unlock、rollback-on-error）、mount point、NMDA、keepalive/重连/退避、凭据加密、callhome 可选。
5. **生命周期与配置**：可嵌入 Go API + 独立二进制、JSON 配置、5 步启动、失败返回错误/启动中止、超时、优雅关闭、health/ready、结构化日志、运行期调级。
6. **可插拔架构**：RESTCONF/NETCONF/AAA/OpenAPI/callhome 作为可启停模块；先不做 Pekko/OSGi/Java binding；集群与 gNMI/BGP 留在插件层之后。

---

*本文仅基于上述静态阅读与一次公开页面抓取；未运行任何构建/测试/基准。*
