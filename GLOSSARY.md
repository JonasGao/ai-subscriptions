# AI Subscriptions

AI 订阅管理应用的统一语言，涵盖订阅、额度、重置周期、查询及代理订阅。

## Language

**订阅（Subscription）**:
用户对一项 AI 服务的使用记录，描述计费、额度或余额及相关跟踪信息。分为周期性订阅和一次性订阅。
_Avoid_: Account

**周期性订阅（Recurring Subscription）**:
按月或按年付费的 AI 服务订阅，其额度可按一个或多个重置周期恢复，并可查询用量。

**一次性订阅（One-time Subscription）**:
不按月/年续费或重置额度的 AI 服务订阅，可以多次人工充值；余额随消耗递减，用尽后可再次充值。

**代理订阅（Proxy Subscription）**:
独立管理的代理服务购买记录，包含名称、月付价格、使用状态及专属标签，并可记录到期日、网址、备注和评分。见 ADR-0009。
_Avoid_: Proxy Account, Proxy Plan

**代理订阅标签（Proxy Subscription Tag）**:
可复用、区分大小写的描述符，只用于描述或标记代理订阅；与 AI 订阅标签分开管理。
_Avoid_: Proxy label, Proxy category

**代理订阅状态（Proxy Subscription Status）**:
代理订阅的使用状态，分为「未使用」「正在使用」和「已过期」，可手动维护；正在使用且设有到期日的订阅会在到期日次日北京时间零点转为已过期。
_Avoid_: Proxy subscription state

**代理订阅到期日（Proxy Subscription Expiration）**:
代理订阅有效期内的最后一个日历日，包含该日；未设到期日表示不限期的流量型订阅。
_Avoid_: Proxy renewal date, proxy reset date

**代理订阅日期提醒（Proxy Subscription Date Notice）**:
关于正在使用且设有到期日的代理订阅相对到期日期的提示信息。
_Avoid_: Automatic expiration status

**代理订阅评分（Proxy Subscription Rating）**:
用户对单条代理订阅的可选评价，以 1–5 的整数星级表示；未评分或清除评分后显示为「未评分」。

**计费周期（Billing Cycle）**:
周期性订阅的付费频率，为月付或年付；与额度重置周期相互独立。
_Avoid_: Payment cycle

**额度窗口（Quota Window）**:
订阅额度在一段时间内可供使用的周期，例如 5 小时、每周或每月。
_Avoid_: Credit period, usage window

**额度重置计划（Quota Reset Schedule）**:
描述额度窗口的重复周期和预期重置时间的跟踪计划；系统记录重置时间，不会替提供商重置额度。每种重置周期每条订阅至多一个。见 ADR-0001/0002。
_Avoid_: Renewal timer, refresh schedule

**重置时间（Reset Time）**:
额度窗口下一次恢复的时间，由额度重置计划推算，或按提供商报告的时间校准。
_Avoid_: Refresh time, renewal time

**额度耗尽（Quota Exhaustion）**:
额度窗口已没有可用额度。
_Avoid_: Out of credits, limit reached

**计划用尽状态（Reset Schedule Exhaustion）**:
额度重置计划上的状态，可手动设置或由用量查询在窗口耗尽时设置。已启用计划处于用尽状态时订阅暂停；用户可手动清除，或在重置时间到达时自动清除。见 ADR-0007。

**重置时间对齐（Reset-Time Alignment）**:
用提供商报告的重置时间覆盖计划的下一重置时间，不改变其重复周期配置。见 ADR-0014。
_Avoid_: Reset-time sync, reset-time correction

**重置时间校准（Reset-Time Calibration）**:
根据提供商报告的重置时间校准重置计划的重复周期及下一重置时间，是重置时间对齐的扩展。见 ADR-0016。
_Avoid_: 反推、回写

**用量（Usage）**:
周期性订阅额度窗口的使用情况快照，可包含额度上限、已用量、剩余量和重置时间；部分提供商只返回使用百分比。

**用量查询（Usage Query）**:
针对周期性订阅向提供商请求用量快照的操作。窗口耗尽时可标记相应的额度重置计划用尽。
_Avoid_: usage window, usage check

**余额（Balance）**:
一次性订阅账户当前合计可用的预付额度，由实时余额查询或手动维护；多笔充值在账户余额中合并，余额本身不标记额度来自哪笔充值。

**余额查询（Balance Query）**:
针对一次性订阅向提供商请求当前可用余额的操作；提供商也可能返回充值、赠送等余额明细。
_Avoid_: credit check

**充值记录（Top-up Entry）**:
一次性订阅的一笔充值金额与发生时间。一次性订阅的累计充值额是所有充值记录金额之和。

**累计充值额（Cumulative Top-up Amount）**:
一次性订阅所有充值记录金额之和，表示历史充值总额，不等于当前可用余额。

**当前充值批次（Current Top-up Batch）**:
按充值时间先后推算时，最早尚未耗尽的充值记录；其后的充值记录视为未开始消耗。

**未耗尽充值总额（Unexhausted Top-up Total）**:
当前充值批次及其后所有充值记录的原始金额合计，用作余额进度的总额；已耗尽的前序充值记录不计入。见 ADR-0019。

**模型查询（Model Query）**:
在提供商或订阅方案支持且具备所需凭据时，向提供商请求可用模型标识的操作，与订阅类型无关；结果只在当前会话使用，不会触发查询冷却。见 ADR-0015。
_Avoid_: Model list query, catalog query

**查询冷却（Query Cooldown）**:
成功执行用量查询或余额查询后的短暂确认期；再次查询需用户确认，失败查询不会开始或重启冷却。
_Avoid_: Rate limit, throttle

**重置时间紧迫度颜色（Reset-Time Urgency Color）**:
依据额度窗口距离重置时间的远近显示的提示颜色，与额度使用比例进度条相互独立。见 ADR-0013。
_Avoid_: Reset countdown, expiry warning

**基于偏移的计划创建（Offset-Based Schedule Creation）**:
输入距当前的时长（如 3d 5h），据此推算重置周期的日期和时刻，后续按推算出的周期重复。见 ADR-0003。
_Avoid_: Relative schedule creation, duration-based schedule

**直接输入计划创建（Direct Input Schedule Creation）**:
直接指定重置周期的日期和时刻，由系统计算下一次重置时间。见 ADR-0003。
_Avoid_: Absolute schedule creation, manual schedule input

**计划创建输入方式（Schedule Creation Input Method）**:
创建额度重置计划时选择基于偏移或直接输入的方式，两者分别适用于按剩余时长或按固定日期和时刻描述计划。见 ADR-0003。

**提供商（Provider）**:
提供 AI 服务的厂商或站点，以创建后不可修改的 id 被订阅和工具引用，可提供零个或多个订阅方案。每个提供商声明支持的订阅类型、凭据表单结构和查询能力，并带有提供商配置，可以是内置提供商或自定义提供商。见 ADR-0020。
_Avoid_: Vendor, service, 服务商

**内置提供商（Built-in Provider）**:
随应用带初始定义的提供商，用户可以修改展示信息、停用或删除，也可以恢复默认（恢复为初始定义）。
_Avoid_: 预定义提供商, 预定义服务商, default provider

**自定义提供商（Custom Provider）**:
用户自己创建的提供商，定义完全由用户维护，可停用或删除。
_Avoid_: 用户提供商, 自定义服务商, 自建 provider

**提供商配置（Provider Config）**:
用户为提供商定义的字符串键值对（例如站点地址），随提供商记录保存，作为脚本入参的 `provider.config` 传给脚本适配器。

**未注册的提供商名称（Unregistered Provider Name）**:
订阅或工具选择「其他」时手动填写的提供商名称，尚未创建为提供商记录；按使用次数统计。
_Avoid_: 自定义提供商名称, 用户自定义名称

**订阅类型（Subscription Type）**:
提供商标注其支持的订阅类别，取值为周期性订阅或一次性订阅；订阅只能选用提供商声明范围内的类型。

**订阅方案（Plan）**:
提供商周期性订阅下的不同服务方案，订阅可选择其一；不同方案可有不同的额度或查询能力。见 ADR-0005。
_Avoid_: 套餐, subscription tier

**查询能力（Query Capability）**:
提供商分别声明是否支持用量查询、余额查询和模型查询；每项启用的能力绑定一个查询适配器。见 ADR-0020。

**查询适配器（Query Adapter）**:
实现某一项查询能力的部件，分为内置适配器和脚本适配器。提供商声明的每项用量、余额或模型查询能力都绑定一个查询适配器。见 ADR-0020。
_Avoid_: handler, 查询插件, query plugin

**内置适配器（Built-in Adapter）**:
随应用一并提供、由程序内置实现定义的查询适配器，按名称被提供商或订阅方案引用，用于需要请求签名或令牌交换的厂商。
_Avoid_: 内置 handler, 原生 provider

**脚本适配器（Script Adapter）**:
用户为某个提供商编写的查询适配器，由程序内嵌的 JS 引擎执行，脚本求值结果是一个函数，只能通过注入 HTTP 库访问网络，一段脚本同时承担该提供商的用量查询和余额查询。站点没有查询接口时，由脚本完成登录并从站点的接口或页面中取得额度。
_Avoid_: 自定义 handler, 插件脚本, 自定义查询

**注入 HTTP 库（Injected HTTP Library）**:
宿主注入脚本适配器的 HTTP 访问接口 `http.request`，脚本只能通过它访问网络。
_Avoid_: fetch, HTTP client, 请求封装

**试运行（Script Dry-Run）**:
在提供商管理页用临时凭据执行一次脚本适配器（选择用量查询或余额查询），不保存凭据，返回结果、报错和脚本日志。
_Avoid_: 测试运行, dry run

**凭据（Credential）**:
订阅访问提供商时使用的认证信息，例如 API Key、密钥对或用户名和密码，加密保存在订阅上。
_Avoid_: 密钥, secret

**凭据字段（Credential Field）**:
凭据表单结构中的一项字段声明：键、标签、输入类型和是否必填。

**凭据表单结构（Credential Schema）**:
提供商声明的全部凭据字段；订阅表单按它录入凭据，查询适配器按它读取凭据。
_Avoid_: 凭据模板, 认证字段

**标签（Tag）**:
可复用、区分大小写的订阅描述符，可关联零条或多条 AI 订阅；未被使用的标签仍可保留。
_Avoid_: Category, label

**分类（Category）**:
订阅的主要分组维度，例如 AI 助手或图像生成。

## Relationships

- **Provider → Plan**: 提供商提供零个或多个订阅方案
- **Subscription → Plan**: 周期性订阅可选择其提供商的订阅方案
- **Subscription → Quota Window**: 周期性订阅可有一个或多个额度窗口
- **Quota Window → Reset Schedule**: 额度窗口可由重置计划跟踪
- **Reset Schedule → Reset Time**: 重置计划确定额度窗口的预期重置时间
- **Billing Cycle ⊥ Quota Reset**: 计费周期和额度重置周期相互独立
- **Subscription → Usage Query**: 周期性订阅支持用量查询
- **Usage Query → Reset Schedule**: 用量查询发现窗口耗尽时，可标记相应重置计划用尽；恢复时可按提供商时间对齐计划
- **Subscription → Balance Query**: 一次性订阅支持余额查询
- **Subscription → Top-up Entry**: 一次性订阅有零条或多条充值记录，累计充值额为记录金额之和
- **Balance + Top-up Entry → Current Top-up Batch**: 按先充先用估算时，账户合计余额映射到当前批次及其后的未耗尽记录
- **Subscription → Model Query**: 两类订阅都可支持模型查询
- **Provider / Plan → Model Query**: 提供商或订阅方案决定可查询的模型目录
- **Provider → Subscription**: 提供商声明支持周期性订阅、一次性订阅或两者，订阅只能选用声明范围内的类型
- **Provider → Query Adapter**: 提供商声明的每项查询能力绑定一个查询适配器，订阅方案可以覆盖所属提供商的内置适配器
- **Provider → Provider Config**: 提供商携带零个或多个提供商配置项，随记录保存并传给脚本适配器
- **Script Adapter → Injected HTTP Library**: 脚本适配器只能通过注入 HTTP 库访问网络
- **Script Dry-Run → Script Adapter**: 试运行执行一次脚本适配器，用临时凭据且不产生订阅数据
- **Provider → Credential Schema**: 提供商声明一个凭据表单结构，该提供商的订阅凭据按它组织
- **Model Query ⊥ Query Cooldown**: 模型查询不触发查询冷却
- **Usage Query / Balance Query → Query Cooldown**: 成功的用量查询或余额查询触发查询冷却
- **Quota Window → Reset-Time Urgency Color**: 重置时间紧迫度颜色提示窗口接近重置的程度
- **Subscription ↔ Tag**: AI 订阅与标签可多对多关联
- **Category ⊥ Tag**: 分类是主要分组，标签是独立的描述维度
- **Proxy Subscription ↔ Proxy Subscription Tag**: 代理订阅与专属标签可多对多关联
- **Proxy Subscription ⊥ Subscription**: 代理订阅与 AI 订阅是独立管理的概念，各有自己的状态和标签
