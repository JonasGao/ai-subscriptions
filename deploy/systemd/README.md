# systemd 用户服务部署（单二进制）

两种部署方式之一（另一种是 Docker，见 `deploy/docker/`）。不依赖 Docker，也不依赖 Node 运行时：用 systemd 用户服务直接跑 Go 单二进制（SolidJS SPA 已 `go:embed` 进二进制）。脚本适配器同样随二进制提供，不需要 Node.js、npm、cgroup 或 `Delegate=yes`，普通用户服务即可使用。构建 SPA 时才需要 Node.js/npm。

## 安装路径

| 内容       | 路径                                                          |
| ---------- | ------------------------------------------------------------- |
| 可执行文件 | `~/.local/bin/ai-subscriptions`（`PREFIX`）                   |
| unit 文件  | `~/.config/systemd/user/ai-subscriptions.service`             |
| 环境变量   | 仓库根 `.env`（`EnvironmentFile`）                            |
| 数据目录   | `DATA_DIR`；未设置则 `~/.local/share/ai-subscriptions`（XDG） |

`PREFIX` 默认 `~/.local`，可覆盖：`make -C deploy/systemd install PREFIX=/usr/local`（后者需要 sudo）。unit 由 `deploy/systemd/ai-subscriptions.service.in` 模板生成，`@BIN@`/`@PROJECT_DIR@`/`@ENV_FILE@`/`@PORT@` 在 install 时替换。

## 安装方式

```bash
make -C deploy/systemd install   # 构建单二进制 → 装到 ~/.local/bin → 写 unit 并 enable
make -C deploy/systemd start
```

`install` 依赖仓库的 `make build`（`web/` 构建 SPA → 暂存 `server/internal/webui/dist` → `go build` 出 `server/bin/ai-subscriptions`），随后 `install -m 755` 到 `PREFIX/bin`。

卸载：

```bash
make -C deploy/systemd uninstall # stop + disable + 删除 unit 与已安装的二进制
```

## 其它目标

```bash
make -C deploy/systemd status    # systemctl --user status
make -C deploy/systemd logs      # journalctl --user -u ai-subscriptions -f
make -C deploy/systemd restart
make -C deploy/systemd enable / disable
make -C deploy/systemd build     # 只构建单二进制
```

## 脚本适配器

脚本适配器由程序内嵌的 goja 引擎执行（纯 Go），不依赖 Node.js、npm、cgroup 或部署环境特权，上面的 unit 模板无需改动（不需要 `Delegate=yes`）。每次执行由同一个二进制启动隐藏子进程 `ai-subscriptions script-run`：父进程控制超时与全局并发，子进程用 Linux `RLIMIT_DATA` 限制内存；脚本失控只终止子进程，不会影响服务进程。内置适配器照常可用，不受这些限制。

| 限制         | 默认值 | 配置方式与范围                                                                    | 超出时的行为                                                                                               |
| ------------ | ------ | --------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------- |
| 超时         | 30 秒  | 按提供商配置 `scriptTimeoutSeconds`（1–300，0 表示默认）；页面「脚本超时（秒）」  | 父进程终止子进程组；查询路由返回 504，错误为 `Script timed out after <N>s`                                 |
| 内存         | 64 MiB | 按提供商配置 `scriptMemoryMiB`（16–512，0 表示默认）；页面「脚本内存上限（MiB）」 | 子进程触及 `RLIMIT_DATA` 硬上限后被终止；错误为 `Script exceeded the <N> MiB memory limit`（查询路由 502） |
| 全局并发     | 2      | 固定为 2，没有环境变量；HTTP 查询、试运行与调度校准共享同一个上限                 | 超出时排队；排队时间不计入脚本超时，请求取消时移出队列                                                     |
| 响应体上限   | 8 MiB  | 固定值，`http.request` 单次响应体                                                 | 报错 `Response body exceeds limit of 8388608 bytes`                                                        |
| 脚本长度上限 | 64 KiB | 固定值，创建/编辑保存时检查                                                       | 拒绝保存，报错 `Script exceeds maximum length of 65536 bytes`                                              |

超时与内存上限保存在 SQLite 的提供商记录上，在「提供商」页编辑自定义提供商时设置，不是环境变量。默认的 64 MiB 是子进程内存上限目标（Linux `RLIMIT_DATA`），不是完整的 JS 堆，脚本实际可用堆更小（默认约一半）；内存限制不依赖 cgroup，也不需要提升服务权限。

**代理**：子进程拿不到服务端的其他环境变量，只继承代理变量 `HTTP_PROXY`、`HTTPS_PROXY`、`NO_PROXY`、`ALL_PROXY`（大小写均可）。把它们写进仓库根 `.env`（由 unit 的 `EnvironmentFile` 加载）即可，`http.request` 会遵循这些变量。

**错误含义**：

- `Script timed out after 30s`（或配置秒数）：脚本执行超过该提供商的超时时间，子进程组已被终止；检查脚本请求数与站点响应，必要时调高「脚本超时（秒）」（上限 300）。排队时间不计入超时。
- `Script exceeded the 64 MiB memory limit`（或配置 MiB 数）：子进程触及 rlimit 内存上限被终止，服务进程不受影响；Go 运行时的 OOM 报错也归为同一错误。减少脚本一次持有的数据，或调高「脚本内存上限（MiB）」（上限 512）。
- `Response body exceeds limit of 8388608 bytes`：单次 `http.request` 响应体超过 8 MiB，改用更小的响应或分批请求。
- `Script must evaluate to a function`：脚本求值结果不是 `(http, kind, subscription, provider) => result` 函数；保存时只检查语法，试运行或真正查询时才检查。
- 试运行返回结果、报错和脚本日志；正常查询不记录脚本输出，临时凭据不保存。

非 Linux 环境没有 rlimit 内存上限实现，子进程会直接报错；该部署面向 Linux。

## 与 Docker 方案的差异

- 该方案依赖仓库内构建产物（`server/bin/ai-subscriptions`），不做镜像隔离；升级需重新 `make install`（重新构建 + 覆盖安装）。
- 读取仓库根的 `.env` 作为 `EnvironmentFile`（因此需要仓库根的 `.env`，而 Docker 方案读 `~/docker/ai-subscriptions/.env`）。文件缺失时 systemd 只告警不阻止启动。
- `PROJECT_DIR` 由 `$(abspath $(CURDIR)/../..)` 推导，即无论从哪里调用都指向仓库根；`WorkingDirectory` 设为仓库根。
- 与 Docker 部署**不可同时启用**（都占用 3000 端口），启用前先 `make down`。
- 需要登录用户会话（`systemctl --user`）；`loginctl enable-linger $USER` 可让服务在未登录时也常驻。
