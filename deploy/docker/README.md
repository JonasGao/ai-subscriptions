# Docker 部署

本目录是 Docker 部署（默认方式）的配置目录：`Makefile`（docker 目标实现）、`docker-compose.yml`（编排定义）、`smoke.sh`（镜像契约自检）、本说明。

根目录 `Makefile` 只是瘦代理，`make deploy` 会转发到本目录执行，命令用法不变。

镜像是**多阶段构建**的 Go 单二进制（ADR-0018）：`node` 阶段构建 SolidJS SPA → `go` 阶段把 `web/dist` 放进 `server/internal/webui/dist` 后以 `CGO_ENABLED=0` 编译 → `distroless/static` 运行。运行镜像内无 shell、无 node、无 wget/curl。`node` 阶段只用于构建 SPA；脚本适配器由程序内嵌的 goja 引擎执行，运行镜像不需要 Node.js、npm 或 cgroup，默认部署即可使用（ADR-0020）。

## 布局

```
deploy/docker/
├── Makefile            # image/deploy/smoke/up/down/restart/status/logs/uninstall
├── docker-compose.yml  # 编排定义（真源）
├── smoke.sh            # 镜像契约自检（非 root、健康检查、数据卷读写、SPA、脚本适配器）
└── README.md
```

运行时目录 `~/docker/ai-subscriptions/` 只保留三样东西，**不放 compose 文件**（避免与仓库双份漂移）：

- `data/` —— 应用数据卷（`ai-subscriptions.db` 与 `backups/` 快照，含用户数据，勿入 git）
- `.env` —— 运行时环境变量（`NEXTAUTH_SECRET`）
- `build.env` —— 可选，机器级构建配置（`NODE_IMAGE` / `GO_IMAGE` / `RUNTIME_IMAGE` / `GOPROXY`）

镜像由仓库根 `Dockerfile` 构建，构建上下文为仓库根（`.dockerignore` 只放行 `server/` 与 `web/`）。

## 基础镜像（构建参数）

`Dockerfile` 的基础镜像不写死，由构建参数决定，默认值对公有源可用：

| 参数            | 默认值                                      | 用途            |
| --------------- | ------------------------------------------- | --------------- |
| `NODE_IMAGE`    | `docker.io/library/node:24-alpine`          | 构建 SPA        |
| `GO_IMAGE`      | `docker.io/library/golang:1.27-alpine`      | 编译单二进制    |
| `RUNTIME_IMAGE` | `gcr.io/distroless/static-debian12:nonroot` | 运行（非 root） |
| `GOPROXY`       | `https://proxy.golang.org,direct`           | Go 模块代理     |

`deploy/docker/Makefile` 会读取 `~/docker/ai-subscriptions/build.env`（存在则覆盖默认值）——机器无外网直连时，在这里配置镜像源与代理，配置留在机器上、不入 git。以下示例列出官方默认值，可在本机按需覆盖：

```bash
NODE_IMAGE=docker.io/library/node:24-alpine
GO_IMAGE=docker.io/library/golang:1.27-alpine
RUNTIME_IMAGE=gcr.io/distroless/static-debian12:nonroot
GOPROXY=https://proxy.golang.org,direct
```

也可临时覆盖：`make image NODE_IMAGE=<registry>/node:24-alpine`（注意：build.env 存在时优先于 shell 环境变量）。

## 常用命令

```bash
make deploy    # 构建镜像 + compose up（日常更新用这个）
make image     # 只构建镜像
make smoke     # 镜像契约自检（另起临时容器，不碰 :3000）
make up        # 启动容器
make down      # 停止并删除容器
make restart   # 重启容器
make status    # 查看容器状态
make logs      # 跟随日志
make uninstall # 删除容器（镜像与 ~/docker 数据保留）
```

以上也可直接在本目录执行：`make -C deploy/docker <target>`。

## compose 关键字段（对外契约，与旧栈逐项一致）

- `ports: "3000:3000"` —— 端口不变。
- `user: "1000:1000"` —— 容器以非 root 运行，uid/gid 对齐宿主机用户，保证数据卷文件可写且宿主侧归属正确（镜像 `USER` 同为 `1000:1000`）。
- `deploy.resources.limits.cpus: "1.0"` / `memory: 512M` —— 资源上限不变（ADR-0018 指标：镜像 <50MB、RSS <150MB；实测镜像 25MB、常驻 RSS 约 6MiB）。
- `volumes: ./data:/data` —— 宿主数据卷挂载。配合 `environment.DATA_DIR: /data`，应用把 SQLite 库与 `backups/` 快照写在 `/data`。
- `env_file: .env` —— 注入 `NEXTAUTH_SECRET`（未写进 compose，避免密钥入库）。
- `healthcheck` —— 探测 `http://127.0.0.1:$PORT/api/health`，`start_period: 15s`，因此 up 后约 15–45 秒才会转为 `healthy`。运行镜像无 shell/wget，探测由二进制自带的子命令执行：`["CMD", "/app/ai-subscriptions", "healthcheck"]`（读 `PORT`，默认 3000；健康返回 0，否则非 0）。
- `restart: unless-stopped` + `logging` 上限（10m × 3）—— 自愈与日志瘦身，不变。

`server/internal/deploycontract` 下的 Go 测试把这些字段逐条钉住（含 Compose 解析与 Dockerfile 阶段检查），改坏会在 `make test` 里红。

## 脚本适配器

脚本适配器随单二进制提供，不依赖 Node.js、npm、cgroup 或容器特权；默认的 distroless 非 root 镜像即可运行。每次执行由服务用同一个二进制启动隐藏子进程 `ai-subscriptions script-run`：父进程负责超时与全局并发，子进程用 Linux `RLIMIT_DATA` 给自己设内存硬上限，脚本失控只终止子进程，不影响服务进程。内置适配器（用量/余额/模型查询的 Go 实现）不受这些限制，照常可用。

### 限制

| 限制         | 默认值 | 配置方式与范围                                                                    | 超出时的行为                                                                                               |
| ------------ | ------ | --------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------- |
| 超时         | 30 秒  | 按提供商配置 `scriptTimeoutSeconds`（1–300，0 表示默认）；页面「脚本超时（秒）」  | 父进程终止子进程组；查询路由返回 504，错误为 `Script timed out after <N>s`                                 |
| 内存         | 64 MiB | 按提供商配置 `scriptMemoryMiB`（16–512，0 表示默认）；页面「脚本内存上限（MiB）」 | 子进程触及 `RLIMIT_DATA` 硬上限后被终止；错误为 `Script exceeded the <N> MiB memory limit`（查询路由 502） |
| 全局并发     | 2      | 固定为 2，没有环境变量；HTTP 查询、试运行与调度校准共享同一个上限                 | 超出时排队；排队时间不计入脚本超时，请求取消时移出队列                                                     |
| 响应体上限   | 8 MiB  | 固定值，`http.request` 单次响应体                                                 | 报错 `Response body exceeds limit of 8388608 bytes`                                                        |
| 脚本长度上限 | 64 KiB | 固定值，创建/编辑保存时检查                                                       | 拒绝保存，报错 `Script exceeds maximum length of 65536 bytes`                                              |

超时与内存上限是提供商记录上的字段，保存在 SQLite 的提供商记录中，在「提供商」页编辑自定义提供商时设置；它不是服务端环境变量。全局并发上限、响应体上限与脚本长度上限在编译时常量里，当前没有环境变量开关。

关于内存上限：默认的 64 MiB 是子进程的内存上限目标（由 `RLIMIT_DATA` 实现，只在 Linux 上生效；本仓库面向 Linux 容器与 Linux systemd），不是完整的 64 MiB JS 堆；扣除 Go 运行时基线后脚本实际可用的堆更小（默认约一半），读取接近 8 MiB 的响应体时也要留出余量。内存上限不需要 cgroup，也不需要给容器加 `privileged`、`cap_add` 或挂载 cgroup。

### 代理

子进程拿不到服务端的其他环境变量，只会继承服务端环境里的代理变量：`HTTP_PROXY`、`HTTPS_PROXY`、`NO_PROXY`、`ALL_PROXY`（大小写均可）。把它们写进 `~/docker/ai-subscriptions/.env`（由 compose 的 `env_file` 注入容器）即可；脚本里的 `http.request` 遵循这些变量决定代理。

### 常见错误含义

- **`Script timed out after 30s`**（或配置的秒数）：脚本整体执行超过该提供商的超时时间，父进程已终止子进程组。常见原因是脚本发了过多请求或目标站点响应慢；检查脚本请求数与站点可用性，必要时调高「脚本超时（秒）」（上限 300）。排队等待名额的时间不计入超时。
- **`Script exceeded the 64 MiB memory limit`**（或配置的 MiB 数）：子进程触及 rlimit 内存上限被终止，服务进程不受影响。常见的脚本侧 Go 运行时 OOM 报错（如 `fatal error: runtime: out of memory`、`cannot allocate memory`）也会归为同一错误；减少脚本一次持有的数据（例如不要解析接近响应体上限的大响应）或调高「脚本内存上限（MiB）」（上限 512）。
- **`Response body exceeds limit of 8388608 bytes`**：单次 `http.request` 响应体超过 8 MiB。改用返回更小数据的接口或分批请求；调高内存上限不会放宽响应体上限。
- **`Script must evaluate to a function`**：脚本求值结果不是 `(http, kind, subscription, provider) => result` 函数。保存时只做语法检查（编译不执行），该问题在试运行或真正查询时才会出现。
- 试运行面板会返回结果、报错和脚本日志；正常查询不记录脚本输出，临时凭据也不会保存。

Linux 之外没有 rlimit 内存上限实现，子进程会直接报错；Docker 与 systemd 方案均按 Linux 环境使用。

## 路径解析：为什么 compose 里用 `./data`、`.env` 这种相对写法

`Makefile` 中的 `COMPOSE` 固定带 `--project-directory ~/docker/ai-subscriptions`。Compose 会把**相对路径（`env_file`、`volumes` 的绑定源）相对 project directory 解析**，而不是相对 compose 文件所在目录。所以：

- `docker-compose.yml` 放在仓库 `deploy/docker/` 下，`./data` 仍解析为 `/home/god/docker/ai-subscriptions/data`；
- `env_file: .env` 解析为 `/home/god/docker/ai-subscriptions/.env`。

这样 compose 文件可以入 git 而部署期数据留在 `~/docker`，且无需写死绝对路径（可移植）。可用下面命令核对解析结果：

```bash
docker compose --project-directory ~/docker/ai-subscriptions \
  -f deploy/docker/docker-compose.yml config
```

注意：正因为依赖 `--project-directory`，**在 `deploy/docker/` 里裸跑 `docker compose up` 会解析到错误路径**，请用 Makefile 目标（或显式带 `--project-directory`）。

## 冒烟自检（make smoke）

`smoke.sh` 在临时端口（默认 13900）起一个一次性容器，逐项验证契约（需要宿主机有 `curl` 与 `python3`，后者用来起本地测试站点）：

1. 镜像 `USER` 为 `1000:1000`；
2. 容器健康检查转 `healthy`（证明 distroless 里二进制自带探测可用）；
3. `GET /api/health` 返回 `{"status":"ok"}`；`GET /` 返回含 `id="root"` 的 SPA 外壳（证明 `go:embed` 生效）；未知 `/api/*` 未登录返回 401、登录后返回 404 JSON；
4. 容器进程实际 uid 为 1000；
5. `DATA_DIR` 指向卷内子目录时容器能自建（无 shell 也要能写卷），宿主侧可读写同一路径；
6. 卷映射为 `<宿主目录>:/data`；
7. 临时登录后 `GET /api/providers` 能看到内置提供商及其用量/余额查询能力（内置查询照常可用）；
8. 创建带脚本适配器的自定义提供商，用只访问本地测试站点的脚本（登录后取用量）执行 `POST /api/providers/{id}/script/dry-run`，校验返回的结果与脚本日志（默认镜像可以执行脚本适配器）。

失败时打印容器日志并以非 0 退出，可直接接进 CI。
