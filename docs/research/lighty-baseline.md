# lighty 24.1.0 性能基线调查（本机实测可行性）

> 调查日期：2026-12-25；工作区：`/root/netconf`；上游源码：`/root/netconf/reference/lighty`。
> 本文件只做可行性调查与准备，**未执行任何构建、启动或压测**；除特别标注"实测"的检查外，所有性能数字均为厂商口径。
> 文中"实测"均指本次调查中实际执行的命令及其输出；所有"估算"均明确标注，待后续实测替换。

## 0. 一句话结论

**可以在本机实测上游 lighty 24.1.0，推荐路径为：下载 24.1.0 tag 源码 tarball，只构建 `lighty-examples` 中的单个 RESTCONF 示例模块（依赖全部取自 Maven Central 24.1.0，无需整仓构建），用受限堆（`-Xmx768m`）启动并采集启动时间/RSS/堆/RESTCONF 吞吐。**
上游 24.1.0 **没有可直接下载的 fat jar 或 release zip**：GitHub Release 只提供源码包；示例和 RNC app 不在 Maven Central；官方二进制是 `ghcr.io/pantheontech/lighty-rnc:24.1.0` 容器镜像（压缩约 215.8 MiB），但本机 Docker daemon 未运行。本机可用内存仅约 2.0–2.2 GiB（且已有约 3 GiB swap 被占用），必须以受限 JVM 堆运行并避免并行构建。

---

## 1. 上游 24.1.0 的 Java / 构建要求

### 1.1 官方要求（24.1.0 tag）

- JDK 21；Maven 3.9.5 或更高。
  - 证据：24.1.0 tag `README.md` 的 "Build & Install" 第 1–2 步，原文 "JDK 21"、"maven 3.9.5 or later"（GitHub：`https://github.com/PANTHEONtech/lighty/blob/24.1.0/README.md`；本次从 tag tarball 解压核验）。
  - 证据：24.1.0 tag `lighty-core/lighty-minimal-parent/pom.xml:25` `<maven.compiler.release>21</maven.compiler.release>`；同文件 `:62` enforcer 规则要求 Maven `3.9.5`。
  - 证据：24.1.0 tag `lighty-applications/lighty-rnc-app-aggregator/README.md:21-22`："Java 21 or later"、"Maven 3.9.5 or later"。
  - 证据：CI 配置 `.github/workflows/build.yml:26` 与 `.github/workflows/publish-rnc.yml:46` 使用 `java-version: 21`（Temurin），`:31`/`:51` 使用 Maven `3.9.9`（工作区 25.0.0-SNAPSHOT 版本，构建方式与 24.1.0 一致）。
- 上游 README 还要求按 odlparent 准备 `~/.m2/settings.xml`。
  - 证据：24.1.0 tag `README.md` "Setup maven" 第 3 步。
  - 实测：本机 `~/.m2` 下只有 `repository/`，没有 `settings.xml`（`ls -la ~/.m2` 输出仅 `repository`）。但 24.1.0 示例的 `mvn validate` 在无 `settings.xml` 下成功（见 §3.3），说明 24.1.0 的 release 构件全部可从 Maven Central 解析，不依赖 ODL snapshot 仓库；若后续构建 workspace 的 `25.0.0-SNAPSHOT` 则很可能需要该 `settings.xml`。

### 1.2 工作区源码版本核对（重要）

- `/root/netconf/reference/lighty` 是 **25.0.0-SNAPSHOT**，不是 24.1.0：
  - `pom.xml:14` `<version>25.0.0-SNAPSHOT</version>`；`pom.xml:12-14` 为 `io.lighty:lighty-aggregator`。
  - `README.md:1` 标题 "lighty.io 25"；`README.md:11` 说明该分支兼容 **OpenDaylight 2026-09 Manganese**。
  - 本地目录没有 `.git`（`git log` 无输出），无法从本地 checkout 直接切到 24.1.0 tag。
- 24.1.0 对应 **OpenDaylight 2026-03 Chromium**（24.1.0 tag `README.md`；工作区 `SECURITY.md:11-13` 亦说明 `24.Y.Z -> Chromium (2026.03)`、`24.1.Z -> Chromium SR1`）。
- 对比 24.1.0 与 25.0.0-SNAPSHOT 可见差异：示例包名不同（24.1.0 示例主类为 `io.lighty.examples.controllers.restconfapp.Main`，本地 25 为 `io.lighty.examples.restconfapp.Main`）、配置/模型 revision 不同（例如 `netconf-node-topology` revision 在 24.1.0 与 25 的配置中不一致）。**因此 24.1.0 基线必须用 24.1.0 tag 源码或 24.1.0 Maven 构件，不能混用本地 25.0.0-SNAPSHOT 源码与 24.1.0 依赖。**
- 24.1.0 tag 确实存在：`git ls-remote --tags https://github.com/PANTHEONtech/lighty.git` 输出 `af582d2294d64e810437a82c232ade4505647a46 refs/tags/24.1.0`；可从 codeload 下载 tarball（本次实测下载 446 KB，`https://codeload.github.com/PANTHEONtech/lighty/tar.gz/refs/tags/24.1.0` 返回 HTTP 200）。
- 24.1.0 release 发布时间：`2026-10-26T12:43:49Z`（GitHub release 页面 `https://github.com/PANTHEONtech/lighty/releases/tag/24.1.0`）。

---

## 2. Release 产物 / fat jar / Maven Central 构件

### 2.1 GitHub Release：只有源码包，没有任何二进制附件（实测）

- `https://github.com/PANTHEONtech/lighty/releases/tag/24.1.0` 的 expanded assets（`https://github.com/PANTHEONtech/lighty/releases/expanded_assets/24.1.0`）只列出：
  - `Source code (zip)`（`/PANTHEONtech/lighty/archive/refs/tags/24.1.0.zip`）
  - `Source code (tar.gz)`（`/PANTHEONtech/lighty/archive/refs/tags/24.1.0.tar.gz`）
- 无 `lighty-rnc-app-24.1.0-bin.zip`、无 fat jar、无任何 `releases/download/...` 链接（`grep releases/download` 无结果）。
- 上游 app 的打包方式本身就是 **jar + `lib/` 目录 + 外层 zip**，不是单文件 fat jar：`lighty-core/lighty-app-parent/pom.xml:91` 设置 `classpathPrefix=lib/`，`:128-135` 用 `maven-dependency-plugin:copy-dependencies` 把运行依赖复制到 `target/lib/`，`:218-229` 再由 assembly 打成 zip；24.1.0 RNC README 也要求先解压 `lighty-rnc-app-<version>-bin.zip` 再 `java -jar`。
- `lighty-rnc-app` / 示例 app 的 POM 明确 `maven.deploy.skip=true`（本地 25：`lighty-examples/lighty-community-restconf-netconf-app/pom.xml:30`、`lighty-applications/lighty-rnc-app-aggregator/lighty-rnc-app/pom.xml:30`；24.1.0 tag 同路径同属性），且 24.1.0 `lighty-core/lighty-minimal-parent/pom.xml:98-125` 的 `excludeArtifacts` 把 `lighty-rnc-app`、`lighty-rnc-app-docker`、`lighty-community-restconf-netconf-app` 等全部排除在发布之外。

### 2.2 官方容器镜像（唯一可直接下载的 24.1.0 二进制）

- Registry：`ghcr.io/pantheontech/lighty-rnc`，tags 列表实测包含 `24.1.0`（也包含 `24.0.0`、`23.2.0`、`latest` 等）：
  - 证据：`curl -H "Authorization: Bearer <token>" https://ghcr.io/v2/pantheontech/lighty-rnc/tags/list` 输出含 `"24.1.0"`。
- `docker manifest inspect ghcr.io/pantheontech/lighty-rnc:24.1.0` 实测（无需 daemon 即可查询）：
  - 9 个 layer，压缩总大小 **215.8 MiB**；其中应用 layer **145.1 MiB**，JDK/基础层约 70.7 MiB。
  - 镜像 config：`JAVA_VERSION=jdk-21.0.12.1+1`，入口 `Entrypoint ["./entrypoint.sh", "lighty-rnc-app-24.1.0.jar"]`，`WorkingDir /lighty-rnc`，暴露 8888。
- 24.1.0 仓库中的 Dockerfile 为 `FROM eclipse-temurin:21-jre-alpine`，`entrypoint.sh` 执行 `exec java $JAVA_OPTS -jar $@`（24.1.0 tag：`lighty-applications/lighty-rnc-app-aggregator/lighty-rnc-app-docker/src/main/docker/Dockerfile`、`.../entrypoint.sh`）。
- 该镜像是**完整 RNC app**（Controller + RESTCONF + NETCONF + AAA + OpenAPI，见 24.1.0 `lighty-rnc-module/pom.xml` 依赖），比 RESTCONF-only 更重；在 2 GiB 可用内存下不优先。
- 本机 `docker info` 实测失败：`failed to connect to the docker API at unix:///var/run/docker.sock; ... no such file or directory`；`/usr/bin/dockerd`、`/usr/bin/containerd` 存在但未运行；`crane`/`skopeo` 未安装（`which` 无输出）。因此当前不能直接 `docker pull/run`；如走镜像路线需先启动 dockerd 或安装 crane/skopeo 做无 daemon 拉取解包。

### 2.3 Maven Central（io.lighty）现状（实测）

- `https://repo1.maven.org/maven2/io/lighty/core/lighty-bom/maven-metadata.xml`：`<release>24.1.0</release>`、`<latest>24.1.0</latest>`，版本列表最后为 `24.0.0`、`24.1.0`，`lastUpdated=20261026132930`。
- 24.1.0 在 Central **存在（HTTP 200）**的构件（逐目录核验）：
  - `io.lighty.core`：`lighty-bom`、`dependency-versions`、`lighty-minimal-parent`、`lighty-parent`、`lighty-app-parent`、`lighty-controller`、`lighty-common`、`lighty-clustering`、`lighty-codecs-util`、`lighty-controller-spring-di`、`lighty-controller-guice-di`
  - `io.lighty.modules`：`lighty-restconf-nb-community`、`lighty-restconf-netty-nb-community`、`lighty-jetty-server`、`lighty-netconf-sb`、`lighty-aaa`、`lighty-openapi`、`lighty-bgp`、`lighty-aaa-encryption-service`
  - `io.lighty.modules.gnmi.southbound`：`lighty-gnmi-sb`
  - `io.lighty.resources`：`singlenode-configuration`、`log4j2-config`、`start-script`、`controller-application-assembly`
  - `io.lighty.applications`：`lighty-app-modules-config`；`io.lighty.applications.rnc`：`lighty-rnc-module`；`io.lighty.applications.rcgnmi`：`lighty-rcgnmi-app-module`
  - `io.lighty.models.test`：`lighty-toaster`
- 24.1.0 在 Central **不存在（HTTP 404）**的构件：
  - `io.lighty.applications.rnc:lighty-rnc-app`
  - `io.lighty.kit.examples.controllers:lighty-community-restconf-netconf-app`、`lighty-community-aaa-restconf-app`、`lighty-community-restconf-actions-app`（BOM 中示例的 groupId 是 `io.lighty.kit.examples.controllers`，不是 `io.lighty.examples`）
  - `io.lighty.core:lighty-controller-springboot`
  - 即：**可直接引用的是核心/模块/资源库，不是可执行 app；app 与示例必须从源码构建或用容器镜像。**
- BOM 中声明的全部 io.lighty 构件见 `lighty-bom-24.1.0.pom`（本次下载到 `/tmp/lighty-bom-24.1.0.pom`）；其中包含 `lighty-rnc-app`、`lighty-rnc-module`、`lighty-app-modules-config`、`lighty-community-*` 等，但发布的只有库模块。
- 24.1.0 tag 的 `lighty-examples/` 包含：
  - `lighty-community-restconf-netconf-app`（Jetty/JAX-RS RESTCONF + OpenAPI + NETCONF）
  - `lighty-community-netty-restconf-app`（Netty RESTCONF + AAA（强制）+ NETCONF）
  - `lighty-community-aaa-restconf-app`、`lighty-bgp-community-restconf-app`、`lighty-community-restconf-actions-app`、`lighty-controller-springboot-netconf`、`lighty-guice-app`、`lighty-gnmi-community-restconf-app`
  - 注意：24.1.0 的 netty 示例同样要求 AAA（`Main.java` 校验 "Netty application requires AAA to be enabled!"，见 24.1.0 tag `lighty-examples/lighty-community-netty-restconf-app/src/main/java/io/lighty/controllers/nettyrestconfapp/Main.java:93`）。
  - 最轻的现成示例是 `lighty-community-restconf-netconf-app`（无 AAA），但仍带 NETCONF 和 OpenAPI；更轻的是自写 RESTCONF-only（见 §4.2）。

---

## 3. 本机环境与约束（实测）

### 3.1 硬件 / 运行时

| 项目 | 实测值 | 命令 |
|---|---|---|
| Java | OpenJDK 21.0.13.1（Ubuntu build，64-bit Server VM） | `java -version` |
| Maven | Apache Maven 3.9.15，Java 21 | `mvn -version` |
| CPU | 12 核 | `nproc` |
| 内存 | 总 15879 MiB；调查开始时 available 2163 MiB（used 13466）；Maven 校验后 available 1978 MiB | `free -m` |
| Swap | 4096 MiB，已用 3000 MiB（约 73%） | `free -m` |
| 磁盘 | `/` 1007G，已用 92G，可用 865G（10%） | `df -h /root` |
| 相关端口 | 8080/8888/8185/2550/1099 当前均空闲 | `ss -ltn \| grep -E ":(8080\|8888\|8185\|2550\|1099)\b"`（无输出） |
| 可用测量工具 | `jcmd`、`jmap`、`jconsole`、`/usr/bin/time`、`curl`、`python3`；`requests 2.32.3` 可导入（有 urllib3 警告） | `which ...`、`python3 -c "import requests"` |
| 缺失的压测工具 | `wrk`/`hey`/`ab`/`siege`/`k6`/`vegeta` 均未安装 | `which wrk hey ab siege k6 vegeta`（无输出） |
| Docker | CLI 29.1.3 存在，daemon 未运行；`dockerd`/`containerd` 二进制存在；无 `crane`/`skopeo` | `docker info`、`which dockerd containerd crane skopeo` |

### 3.2 网络与 Maven 缓存（实测，直接影响构建成本）

- Maven Central 可达；3 MB 实测下载：`guava-33.4.0-jre.jar` **3,080,298 B / 2.807 s = 1,097,352 B/s（约 1.05 MiB/s）**（`curl -w` 输出 `speed_KBps=1097352`）。小文件（175 KB）测试为 108 KB/s，主要受请求延迟影响。
- `raw.githubusercontent.com` 多次连接超时（`curl` 报 `Failed to connect ... port 443 after ... timed out`）；`codeload.github.com`、`github.com`、`repo1.maven.org`、`ghcr.io` 可用。**因此下载 24.1.0 源码请用 codeload tarball，不要依赖 raw.githubusercontent。**
- `~/.m2/repository` 已有 3.2 GiB 缓存（其中 `com` 2.2G、`org` 825M；`org/opendaylight` 仅 65M，是旧版本），**没有 24.1.0 的 io.lighty 构件，也没有 2026-03 ODL 构件**（调查前 `find ~/.m2/repository -path "*24.1.0*"` 无结果）；因此 24.1.0 依赖需要新下载。

### 3.3 可行性的关键实测：单模块 POM 校验成功（未编译）

在下载的 24.1.0 源码中，只对示例模块执行了 `validate`（不做编译/下载 jar），验证父 POM 相对路径链、`dependency-versions`/`lighty-bom` 导入、enforcer 规则在脱离整仓 reactor 时可用：

```
cd /tmp/lighty-24.1.0-src/lighty-24.1.0
MAVEN_OPTS="-Xmx512m" /usr/bin/time -f "ELAPSED=%es MAXRSS=%MKB" \
  mvn -B -ntp -f lighty-examples/lighty-community-restconf-netconf-app/pom.xml validate
```

实测结果：

```
[INFO] Building io.lighty.kit.examples.controllers:lighty-community-restconf-netconf-app 24.1.0
[INFO] --- enforcer:3.6.3:enforce (enforce-maven) @ lighty-community-restconf-netconf-app ---
[INFO] Rule 0: org.apache.maven.enforcer.rules.version.RequireMavenVersion passed
[INFO] BUILD SUCCESS
[INFO] Total time:  02:42 min
ELAPSED=163.76s MAXRSS=220432KB
```

要点：
- **即使只做 POM 解析也需要约 2 分 42 秒**（大量串行远程 POM 请求；Maven 进程峰值 RSS 约 215 MiB），说明首建时间主要花在依赖解析，而不是编译。
- 成功后 `~/.m2/repository/io/lighty` 下出现 18 个 24.1.0 POM。
- 这证明：**不需要构建整仓**，示例模块可以单独用 24.1.0 tag 的父 POM 相对路径 + Central 上的 24.1.0 构件解析。`package` 阶段仍需下载运行期 jar（本次刻意未跑，避免拖慢后续步骤）。

---

## 4. 本机跑起最小 lighty 的可行路径与成本

### 4.1 路径 A（推荐）：只构建上游 24.1.0 RESTCONF-NETCONF 示例单模块

**做法**：下载 24.1.0 tag tarball（446 KB，实测），进入示例模块，直接 `mvn package -DskipTests`（只构建该模块，不回放整仓 reactor）。

**为什么可行**：
- 示例 POM 的父链 `lighty-app-parent -> lighty-parent -> lighty-minimal-parent` 在 tarball 中通过 `relativePath` 解析；父 POM 导入的 `lighty-bom`/`dependency-versions` 24.1.0 在 Central 上。
- 示例依赖（`io.lighty.modules:lighty-netconf-sb`、`lighty-restconf-nb-community`、`lighty-openapi`、`io.lighty.applications:lighty-app-modules-config`、`org.opendaylight.netconf:rfc8639-impl`）及 `lighty-app-parent` 需要的资源构件（`singlenode-configuration`、`log4j2-config`、`start-script`、`controller-application-assembly`）24.1.0 均在 Central（§2.3）。
- `lighty-app-parent` 的 `lighty-controller-app` profile 会在 `src/main/java` 存在时自动激活，加入 `lighty-controller` 并配置 Main-Class、`lib/` classpath 和 zip assembly（`lighty-core/lighty-app-parent/pom.xml:59-75, 85-100, 218-229`）。

**产出**：`lighty-community-restconf-netconf-app-24.1.0-bin.zip`（含 `lighty-community-restconf-netconf-app-24.1.0.jar` + `lib/` + 配置），不是 fat jar。

**默认行为**：无参数启动时使用默认配置，启动 Controller + Jetty RESTCONF + OpenAPI + NETCONF SBP；RESTCONF 默认 `127.0.0.1:8888`，context path `restconf`，无 AAA 认证（24.1.0 `RestConfConfiguration.java:37-39` 默认值：loopback、8888、"restconf"）。启动完成日志为 `lighty.io and RESTCONF-NETCONF started in ...`（24.1.0 `Main.java:117`；本地 25 同位置 `Main.java:117`），给定 `ModulesConfig` 默认模块超时 60 秒（本地 `lighty-applications/lighty-app-modules-config/.../ModulesConfig.java:27`）。

**成本（含估算，待实测）**：
- 时间：本次实测 POM 解析 `validate` 已用 **2:42**；`package -DskipTests` 还要下载运行期依赖（估算约 100–150 MB 压缩体积，见下）并编译/打包。按实测 ~1.05 MiB/s 估算下载 2–3 分钟、编译打包 1–3 分钟，**首建总计约 5–10 分钟**（估算，未实测；不含后续重启）。
- 依赖体积：可用完整 RNC 镜像的 app layer 145.1 MiB（压缩，含 RNC 全部依赖）作为上界；本示例不含 AAA/BGP，估算压缩下载量 100–150 MiB、解压后 classpath 约 200–350 MiB（估算）。实际值需 `du -sh ~/.m2/repository` 与 `du -sh target/lib` 记录。
- 内存：Maven `validate` 峰值 RSS 约 215 MiB；编译阶段预计 300–500 MiB（`MAVEN_OPTS=-Xmx512m` 足够）；运行期用 `-Xmx768m` 起步（见 §4.5/§6）。**构建与运行不要同时进行**，否则 2 GiB 可用内存容易触发 swap。
- 磁盘：865 GiB 可用，依赖缓存与解压产物约 0.5–1 GiB，无压力。

### 4.2 路径 B（更轻，需少量改代码）：RESTCONF-only 最小应用

**做法**：以 24.1.0 的 `lighty-community-restconf-netconf-app` 的 `Main.java` 为蓝本，删掉 OpenAPI 和 NETCONF 启动段（24.1.0 `Main.java` 中第 3、4 步；对照本地 25 `Main.java:146-176`），只保留：
1. `LightyControllerBuilder` 启动 Controller；
2. `LightyJettyServerProvider` + `CommunityRestConfBuilder` 启动 RESTCONF（`withWebSecurer` 不设置即无认证）；
POM 依赖缩减为：
- `io.lighty.core:lighty-controller`（24.1.0）
- `io.lighty.modules:lighty-restconf-nb-community`（24.1.0，传递带入 `lighty-jetty-server`、Jersey、ODL restconf-nb）
- 可选 `io.lighty.applications:lighty-app-modules-config`（或直接常量 60 秒超时）
- `io.lighty.resources:singlenode-configuration`（提供 classpath 上的 `singlenode/pekko-default.conf`、`singlenode/factory-pekko.conf`、`configuration/initial/*.conf`；实测该 jar 仅 6 KB，内容已 `unzip -l` 核对）
- `io.lighty.resources:log4j2-config`（1 个 `log4j2.xml`，实测 2.7 KB）
- 日志传递依赖：`lighty-parent` 已声明 `slf4j-api`、`log4j-slf4j2-impl`、`log4j-core`、`log4j-api`（可从 `lighty-controller` 的父 POM 传递，建议在最小 POM 中显式声明以避免依赖父 POM 传递行为）。

**可行性依据**：
- `ControllerConfigUtils.getDefaultSingleNodeConfiguration()` 使用默认模型集并读取 classpath 的 Pekko 配置（24.1.0 `ControllerConfigUtils.java:203-245`；本地 25 同文件同逻辑）。
- `RestConfigUtils.getDefaultRestConfConfiguration()` 返回 loopback:8888/restconf（24.1.0 `RestConfConfiguration.java:37-39`）。
- 所需构件全部在 Central 24.1.0（§2.3），`lighty-controller`、`lighty-restconf-nb-community`、`lighty-jetty-server` 的 jar 都很小（实测 Central `content-length`：50 KB、20 KB、18 KB；重量在 ODL/第三方传递依赖）。
- 构建产物同样可沿用 `lighty-app-parent` 的 jar+`lib/`+zip 方式，或简单用 `mvn dependency:copy-dependencies` + `java -cp`。

**成本（估算）**：比路径 A 少 `lighty-netconf-sb`、`lighty-openapi`、`rfc8639` 及其依赖，下载量和 classpath 更小（估算压缩下载 70–120 MiB）；启动时间与内存预计更低，但**未实测**。代价是需要维护一份约 80–100 行的简化 `Main` 和 POM。

### 4.3 路径 C（不推荐作为首选）：直接运行官方容器镜像

- 已确认 `ghcr.io/pantheontech/lighty-rnc:24.1.0` 存在，压缩 215.8 MiB → 按 1.05 MiB/s 估算下载约 3.5 分钟，解压后磁盘约 400–500 MiB（估算）。
- 但本机 Docker daemon 未运行（实测 `docker info` 失败），且无 crane/skopeo；若要使用，需要先启动 dockerd（WSL 环境未验证可行）或安装工具用 Registry API 手动拉层解包。该路线在本机不可"开箱即用"。
- 镜像是完整 RNC app（Controller + RESTCONF + NETCONF + AAA + OpenAPI），内存需求高于 RESTCONF-only；在 2 GiB 可用内存下风险更大。仅在需要复现官方打包产物或验证容器部署时再考虑。

### 4.4 路径 D（不建议）：整仓构建

- `mvn clean install -DskipTests` 会构建 `lighty-applications`、`lighty-core`、`lighty-examples`、`lighty-modules`、`lighty-resources`、`lighty-models` 全部模块，需要额外编译大量模块/测试（即使 `-DskipTests`），在 2 GiB 可用内存与本机网络下耗时和内存风险最高。
- 且本地工作区源码是 25.0.0-SNAPSHOT，不能用于 24.1.0 基线；如果要用 24.1.0 整仓构建，仍需先下载 tag 源码。**不推荐，仅作备选。**

### 4.5 路径成本汇总（估算 vs 实测）

| 路径 | 需要网络下载 | 预计首建时间 | 运行内存策略 | 备注 |
|---|---|---|---|---|
| A：示例单模块 | ~100–150 MiB（估算） | 实测 POM 解析 2:42；完整首建估 5–10 分钟 | `-Xmx768m` | 推荐；无代码改动，产出 zip+jar+lib |
| B：RESTCONF-only | ~70–120 MiB（估算） | 估 4–8 分钟（估算） | `-Xmx512m~768m` | 最轻；需裁剪 Main/POM |
| C：RNC 镜像 | 215.8 MiB（实测压缩大小） | 拉取约 3.5 分钟（估算）+ 解包 | 完整 RNC，更吃内存 | daemon 未运行，暂不可直接用 |
| D：整仓构建 | 数百 MiB（估算） | 10 分钟以上（估算） | 高风险 | 不推荐 |

> 说明：以上"预计时间/体积"除明确标注"实测"外均为估算；下一步实测时用 `/usr/bin/time`、`du -sh` 记录实际值并回填本表。

---

## 5. 可引用性能数字（**全部为厂商口径**，非本机实测）

> 以下来自 PANTHEON.tech / lighty.io 官网与上游仓库；多数没有实验日期、硬件代际较老，且协议/负载不同，**不能直接与本机结果横比**，只能作为"厂商声称的量级"引用。

| 来源 | 测试对象 / 方法 | 厂商公布数字 | 备注 |
|---|---|---|---|
| lighty.io 官网用例 [ONAP SDN-C migration](https://lighty.io/use-cases/onap-sdnc.html)（本次 WebFetch 读取） | 迁移到 lighty.io 的 ONAP SDN-C 容器 vs 原 OpenDaylight 版；启动从容器 init 脚本开始计时；测试图 1000 次迭代；容器 4 核 | 启动 **388 s → 147 s（约 2.6×）**；启动后内存 **1.125 GiB → 613.1 MiB（-45%）**（页面表格写作 "1,125 GiB"，按上下文应为 1.125 GiB）；负载下内存 **1.246 GiB → 937 MiB（-25%）**；测试图 1.49 s → 1.2 s（-19%）；CPU 115.27% → 108.06% | 无发布日期；基于 ONAP 负载，不是裸 controller 启动 |
| lighty.io 官网用例 [SONiC](https://lighty.io/use-cases/sonic.html)（本次 WebFetch 读取） | lighty.io 南向插件向 SONiC 下发 ACL；RESTCONF vs gNMI、单/多 session | 峰值 **gNMI 92.56 ACL/s**（单 session、1000 请求、1.35 MB/s、10.82 s）；**RESTCONF 63.88 ACL/s**（单 session、1000 请求、0.87 MB/s、5.39 s）；10000 请求时降至 gNMI 47.21 ACL/s、RESTCONF 38.26 ACL/s；多 session 更差（RESTCONF 1000 请求 45.71 ACL/s；gNMI 22.10 ACL/s） | 环境：Intel i7-6820HQ 2.70 GHz、2 核、11.21 GB RAM、Ubuntu 18.04.1；页面注明单持久 session 优于每请求建 session；无日期、无 benchmark 详情链接；不是 RESTCONF 通用吞吐基线 |
| lighty.io 官网用例 [NETCONF testing](https://lighty.io/use-cases/netconf-testing.html)（本次 WebFetch 读取） | controller + 2 个 NETCONF simulator（Toaster/Topology）在同一 JVM 内运行 3 层集成测试 | 启动 controller+2 simulator **约 2 s**；总运行时间 `<12 s`（约 12 s）；三层全部关闭 **约 0.08 s**；订阅测试约 0.3 s、datastore 读/删约 0.1 s、topology RPC 约 0.6 s | 环境：Intel i7-4810MQ、16 GB DDR3、**JDK 8**、Ubuntu 18.04；未报告内存/吞吐；旧 JDK 与现在 JDK 21 不可直接比 |
| 上游 24.1.0 RNC README 示例日志（`lighty-applications/lighty-rnc-app-aggregator/README.md:44`，24.1.0 tag；本地 25 同文件 `:44`） | 完整 RNC app 启动 | 示例日志：`RNC lighty.io application started in 5989.108ms`（约 6 s） | 只是 README 的示例输出，**不是受控基准**；未说明硬件、JVM 参数与配置 |
| 上游 README 特性说明（工作区 `README.md:15`） | 定性描述 | "Improved memory management & speed" | 无数字 |
| lighty.io 首页（本次 WebFetch 读取） | 汇总宣称 | ONAP SDN-C 启动约 2.6×、RAM -45%；SONiC 最高 92 ACL/s；通用宣称比标准 ODL/Karaf 启动更快、内存更低（无数字） | 与上述用例页同源，均为厂商口径 |

**仓库内未找到可引用的性能基准脚本或数字**：在 `/root/netconf/reference/lighty` 对 `*.md/*.adoc/*.txt` 搜索 `benchmark|throughput|startup time|memory footprint|performance test|req/s|requests per second|heap` 无任何命中（`grep -rniE ...` 输出为空）；`docs/ODL-migration-guide.md` 也无数字。若后续需要"受控基准"，只能以本机实测为准。

---

## 6. 稍后实测的具体步骤与命令草案

> 原则：先构建（受限内存、单线程）、再启动（`-Xmx768m` 并带 NMT）、分 3 次记录启动时间、启动后与压测后各采一次内存、压测用 Python 多线程/连接复用（本机无 wrk/ab/hey）。全部命令在 `/root/netconf/bench/` 下执行，不写入上游源码目录。

### 6.1 步骤 0：记录环境（开始前与结束时各一次）

```bash
mkdir -p /root/netconf/bench && cd /root/netconf/bench
{
  date -Is
  java -version 2>&1
  mvn -version 2>&1 | head -3
  nproc
  free -m
  df -h /root | tail -1
  ss -ltn | grep -E ':(8080|8888|8185|2550|1099)\b' || echo "ports free"
} | tee env-before.txt
```

### 6.2 步骤 1：下载 24.1.0 源码并构建示例单模块（路径 A）

```bash
cd /root/netconf/bench
curl -sSL -o lighty-24.1.0.tar.gz \
  https://codeload.github.com/PANTHEONtech/lighty/tar.gz/refs/tags/24.1.0
sha256sum lighty-24.1.0.tar.gz | tee lighty-24.1.0.tar.gz.sha256
tar -xzf lighty-24.1.0.tar.gz

cd lighty-24.1.0/lighty-examples/lighty-community-restconf-netconf-app

# 只构建当前模块（不构建整仓）；跳过测试编译；单线程；受限 Maven 堆
MAVEN_OPTS="-Xmx512m -XX:MaxMetaspaceSize=256m" \
/usr/bin/time -v -o /root/netconf/bench/build.time.txt \
mvn -B -ntp -Dmaven.test.skip=true package \
  | tee /root/netconf/bench/build.log

# 记录依赖体积与实际时间
du -sh ~/.m2/repository
du -sh target/lib target/*-bin.zip target/*.jar
```
> 注意：`-Dmaven.test.skip=true` 同时跳过测试编译与执行（比 `-DskipTests` 更适合内存/时间受限场景）。
> 若构建失败先看 `build.log` 末尾；不要改用不定版本的 SNAPSHOT 依赖。

### 6.3 步骤 2（可选，若走路径 B）：RESTCONF-only 最小应用

在 `/root/netconf/bench/lighty-restconf-only/` 新建独立 Maven 工程（不修改上游树），POM 要点：

```xml
<project ...>
  <modelVersion>4.0.0</modelVersion>
  <groupId>local.bench</groupId>
  <artifactId>lighty-restconf-only</artifactId>
  <version>1.0.0</version>
  <properties>
    <maven.compiler.release>21</maven.compiler.release>
    <project.build.sourceEncoding>UTF-8</project.build.sourceEncoding>
  </properties>
  <dependencyManagement>
    <dependencies>
      <dependency>
        <groupId>io.lighty.core</groupId>
        <artifactId>lighty-bom</artifactId>
        <version>24.1.0</version>
        <type>pom</type>
        <scope>import</scope>
      </dependency>
    </dependencies>
  </dependencyManagement>
  <dependencies>
    <dependency><groupId>io.lighty.core</groupId><artifactId>lighty-controller</artifactId></dependency>
    <dependency><groupId>io.lighty.modules</groupId><artifactId>lighty-restconf-nb-community</artifactId></dependency>
    <dependency><groupId>io.lighty.resources</groupId><artifactId>singlenode-configuration</artifactId></dependency>
    <dependency><groupId>io.lighty.resources</groupId><artifactId>log4j2-config</artifactId></dependency>
  </dependencies>
</project>
```

`Main.java` 可直接从 24.1.0 示例复制后删减：保留 `ControllerConfigUtils.getDefaultSingleNodeConfiguration(RestConfConfigUtils.YANG_MODELS)`（或 `getDefaultSingleNodeConfiguration()` + 将 `RestConfConfigUtils.YANG_MODELS` 作为 additional models，参考 24.1.0 `Main.java:96-106`）、Controller 启动、`LightyJettyServerProvider` + `CommunityRestConfBuilder`（24.1.0 `Main.java:138-159` 的 1、2 步）；删除 OpenAPI 与 NETCONF 段及其 import/依赖。构建命令同 §6.2，产物用 `mvn dependency:copy-dependencies -DoutputDirectory=target/lib` 后 `java -cp "target/classes:target/lib/*" local.bench.Main`，或复制 `lighty-app-parent` 的 jar+lib 打包配置。

> 建议先跑通路径 A（零代码改动），再决定是否花时间做 B；两者都记录相同指标，便于比较。

### 6.4 步骤 3：启动时间与内存采集（路径 A 产物）

```bash
cd /root/netconf/bench/lighty-24.1.0/lighty-examples/lighty-community-restconf-netconf-app
unzip -q target/lighty-community-restconf-netconf-app-24.1.0-bin.zip -d /root/netconf/bench/run-a
cd /root/netconf/bench/run-a/lighty-community-restconf-netconf-app-24.1.0

# 第 1 次（冷启动，重复 3 次：每次重启 JVM，记录 log 中的 started in 与端口就绪时间）
JAVA_OPTS="-Xms256m -Xmx768m -XX:MaxMetaspaceSize=256m -XX:NativeMemoryTracking=summary -Dlog4j2.disable.jmx=true"
for i in 1 2 3; do
  T0=$(date +%s.%N)
  java $JAVA_OPTS -jar lighty-community-restconf-netconf-app-24.1.0.jar \
    > /root/netconf/bench/run-a-${i}.log 2>&1 &
  PID=$!
  # 轮询 RESTCONF 就绪（最多 120 s；本机无 bc，用 awk 计算差值）
  timeout 120 bash -c 'until [ "$(curl -s -m 2 -o /dev/null -w "%{http_code}" http://127.0.0.1:8888/restconf/operations || true)" = "200" ]; do sleep 0.2; done'
  T1=$(date +%s.%N)
  echo "run ${i}: port-ready wall=$(awk -v a="$T0" -v b="$T1" 'BEGIN{printf "%.3f", b-a}') s pid=$PID"
  grep -E "started in|stopped in" /root/netconf/bench/run-a-${i}.log
  # 内存快照：JVM 堆、NMT、进程 RSS、PSS
  jcmd $PID GC.heap_info            | tee /root/netconf/bench/run-a-${i}.heapinfo.txt
  jcmd $PID VM.native_memory summary | tee /root/netconf/bench/run-a-${i}.nmt.txt
  ps -o pid,rss,vsz,etime -p $PID   | tee /root/netconf/bench/run-a-${i}.ps.txt
  grep -E '^(Rss|Pss|Private)' /proc/$PID/smaps_rollup | tee /root/netconf/bench/run-a-${i}.smaps.txt
  # 压测（§6.5）后再次采样；随后优雅关闭
  kill -TERM $PID; wait $PID
  grep -E "stopped in" /root/netconf/bench/run-a-${i}.log
  sleep 2
done
```

要点：
- **启动时间两路口径**都要记录：(a) `run-a-*.log` 中 `lighty.io and RESTCONF-NETCONF started in ...`（Guava Stopwatch 输出，可能是 ms 或 s，需正则兼容）；(b) 从进程启动到 `GET /restconf/operations` 返回 200 的 wall-clock。
- **内存三口径**：JVM 堆（`jcmd GC.heap_info`）、进程 RSS（`ps`）、PSS/Private（`/proc/$PID/smaps_rollup`）；NMT 需启动时加 `-XX:NativeMemoryTracking=summary`。另记录 `-Xmx` 与是否触发 swap（`grep -i swap /proc/$PID/status` 可看 VmSwap）。
- 默认 `-Xmx768m` 是保守值；若启动失败/报 OOM，先用 `-Xmx512m` 试探下界，再以 1024m 验证上限——**每次只改一个变量**并记录。
- `-Dlog4j2.disable.jmx=true` 可关闭默认 1099 JMX（避免端口冲突与额外线程）；若要观察 JMX 可去掉，但记录一致配置。

### 6.5 步骤 4：RESTCONF 吞吐（本机无 wrk/ab/hey，用 Python `requests`）

目标接口（24.1.0 示例 README 推荐）：`GET /restconf/operations`（轻量）与 `GET /restconf/data/network-topology:network-topology?content=config`（datastore 读）。脚本草案：

```python
# /root/netconf/bench/load.py
import sys, time, threading, statistics
import requests

URL = sys.argv[1]                  # e.g. http://127.0.0.1:8888/restconf/operations
CONC = int(sys.argv[2])            # 1 / 4 / 8
DURATION = float(sys.argv[3])      # 30

lat, codes = [], {}
lock = threading.Lock()
stop_at = time.time() + DURATION

def worker():
    s = requests.Session()
    local_lat, local_codes = [], {}
    while time.time() < stop_at:
        t0 = time.perf_counter()
        try:
            r = s.get(URL, timeout=10)
            code = r.status_code
        except Exception as e:
            code = type(e).__name__
        dt = (time.perf_counter() - t0) * 1000.0
        local_lat.append(dt); local_codes[code] = local_codes.get(code, 0) + 1
    with lock:
        lat.extend(local_lat)
        for k, v in local_codes.items(): codes[k] = codes.get(k, 0) + v

ts = [threading.Thread(target=worker) for _ in range(CONC)]
t0 = time.time()
for t in ts: t.start()
for t in ts: t.join()
wall = time.time() - t0
lat.sort()
p = lambda q: lat[min(len(lat)-1, int(q*len(lat)))] if lat else float('nan')
print(f"url={URL} conc={CONC} wall={wall:.2f}s reqs={len(lat)} rps={len(lat)/wall:.1f} "
      f"p50={p(.5):.1f}ms p95={p(.95):.1f}ms p99={p(.99):.1f}ms codes={codes}")
```

执行（每个并发级别独立重启或串行执行，并记录压测后内存）：

```bash
# 先启动 app（同 §6.4，后台），再：
for c in 1 4 8; do
  for u in "http://127.0.0.1:8888/restconf/operations" \
           "http://127.0.0.1:8888/restconf/data/network-topology:network-topology?content=config"; do
    python3 /root/netconf/bench/load.py "$u" "$c" 30 | tee -a /root/netconf/bench/load.txt
  done
done
```

注意：
- 本机 `requests` 有 urllib3 版本警告但可导入（实测 `requests 2.32.3`）；若异常可改用 stdlib `http.client`。
- 吞吐对比的价值在于**同一负载、同一机器、同一 JVM 配置下**相对比较（如 24.1.0 vs 25.0.0-SNAPSHOT、RESTCONF-only vs 含 NETCONF/OpenAPI），不要与 §5 的厂商数字直接对照。
- 压测完成后再次执行 §6.4 的 `jcmd GC.heap_info`/`ps RSS`/`smaps_rollup`，记录"负载后内存"。

### 6.6 步骤 5：关闭与清理

- 用 `kill -TERM $PID`（触发 shutdown hook，日志会有 `... stopped in ...`）；确认 `ss -ltn | grep :8888` 为空。
- 保留日志与指标文件在 `/root/netconf/bench/`（`env-before.txt`、`build.time.txt`、`build.log`、`run-a-*.log/*.heapinfo/*.nmt/*.ps/*.smaps`、`load.txt`、`run-a-*.log`），再把实测值回填本文档 §4.5 与第 7 节。

### 6.7 结果记录模板（后续填）

| 指标 | 路径 A（示例） | 路径 B（RESTCONF-only） | 备注 |
|---|---|---|---|
| 首建 wall time / Maven 峰值 RSS | 待测 | 待测 | 已有 `validate` 基线 2:42 / 215 MiB |
| 依赖下载体积 / `target/lib` 大小 | 待测 | 待测 | 估算见 §4.5 |
| 启动 wall time（3 次中位数） | 待测 | 待测 | 同时记录 log `started in` |
| 启动后 RSS / PSS / 堆 used & committed | 待测 | 待测 | `-Xmx768m` |
| 压测后 RSS / PSS / 堆 used | 待测 | 待测 | 负载后 |
| RESTCONF GET RPS / p50 / p95 / p99（c=1/4/8） | 待测 | 待测 | `/restconf/operations` 与 datastore GET |
| 关闭时间 / 端口释放 | 待测 | 待测 | `stopped in` |

---

## 7. 风险、未验证项与后续确认

1. **本次没有执行构建、启动和压测**。§4.5 与 §6.7 中除 `validate` 的 2:42/215 MiB、tarball 446 KB、镜像 215.8 MiB、下载 1.05 MiB/s 外，全部是估算或待测；文档中已逐项标注。
2. **内存是最大约束**：`free -m` 实测 available 仅约 1.98–2.16 GiB，swap 4 GiB 已用 3 GiB。运行 JVM 必须显式设 `-Xmx`（建议从 768m 起，失败降到 512m），并在压测时监控是否换页；构建与运行不要并行。
3. **Maven 网络延迟明显**：仅 POM 解析就耗时 2:42（163.76 s）；完整构建的 jar 下载可能同样以分钟计。不要用 `raw.githubusercontent.com`（本次多次超时）；无关任务不要同时占用网络。
4. **`settings.xml` 未配置**：24.1.0 release 构件的 `validate` 已成功，但未验证完整 `package`；如遇 repository/plugin 解析问题，按 README 放入 odlparent `settings.xml` 后重试，并把该变更记为环境差异。
5. **版本边界**：工作区 `/root/netconf/reference/lighty` 是 `25.0.0-SNAPSHOT`（ODL Manganese 2026-09），不是 24.1.0（Chromium SR1）。本文档所有 24.1.0 结论来自 GitHub 24.1.0 tag tarball 与 Maven Central 24.1.0 构件；**不要将 25.0.0-SNAPSHOT 的数字混作 24.1.0 基线**。
6. **容器路线未验证**：`docker info` 失败（daemon 未运行），未尝试启动 dockerd；镜像拉取/运行所需内存也未实测。若后续必须用官方镜像，需额外评估 dockerd 启动与 215.8 MiB（压缩）拉取成本。
7. **厂商数字不可直接横比**：ONAP 数字来自容器化 SDNC 迁移（含 ONAP 业务负载）、SONiC 来自 ACL 下发、NETCONF testing 使用 JDK 8 与旧 i7；且多页无发布日期。本机实测应作为"同一硬件/同一 JDK/同一配置下的内部对照基线"，引用厂商数字时务必标注口径与 URL。
8. **示例默认带 NETCONF/OpenAPI**：路径 A 的启动时间/内存包含这两个模块；若要"纯 controller + RESTCONF"基线，需执行路径 B，或至少在报告中说明路径 A 的包含项，避免误读为 lighty core 的裸开销。
