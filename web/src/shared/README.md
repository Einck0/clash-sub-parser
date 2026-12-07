# 新前端共享层（CSP 011）

这是 `src/main.ts → app/bootstrap.ts → app/Application.vue` 实际使用的基础层，不是旧 `App.vue` 的适配层。011业务页面沿用已通过的框架逐域接入；源码存在不等于当前SHA云测、视觉或完整业务验收通过，交付证据由本轮独立报告追踪。

## 依赖方向与装配

- `app/` 负责实例生命周期、路由、导航、provider 与会话协调。
- `features/<domain>/` 负责该域的读写合同、query keys、草稿与页面；只依赖 `shared/` 或其他域明确提供的组件/查询。检测作业运行由probes域管理，不把网络query loading当作探针运行。
- `shared/` 不导入业务域实现。`services.ts` 只定义注入合同；`features/auth/session.ts` 实现会话，bootstrap 将它注入。
- 新代码不要导入旧 `api/client.ts`、`locales/`、`ui/`、`router/` 或 `useAuth.ts`。旧模块暂留用于业务合同调查与领域回归，不参与新入口的运行时依赖。
- `app/navigation.ts` 是九个工作区的懒加载、页面标题 key、导航分组及移动主入口的单一来源；`app/router.ts` 使用 history，不使用 hash。根路径进入 `/nodes`。Go 原有 SPA fallback 已支持深链接，无后端变更。

## 运行时服务

```ts
import { useServices } from '../../shared/services'
const { api, session, queryClient } = useServices()
```

`servicesKey: InjectionKey<Services>` 由 bootstrap 提供，每次应用装配创建独立实例。不要创建第二个全局 QueryClient 或会话单例。

`Session` 的只读响应式入口：

- `state: Readonly<Ref<'checking' | 'ready' | 'signedOut' | 'error'>>`
- `status: Readonly<Ref<AuthStatus | null>>`，`AuthStatus = { mode: 'open' | 'protected'; authenticated: boolean; subject: string }`
- `failure: Readonly<Ref<'unavailable' | 'invalid' | 'empty' | 'logoutUnconfirmed' | null>>`
- `pending`、`epoch`、`canRead`；只有 `canRead` 为 true 才启用私有查询。安全设置写入期间暂停新query但保留ready壳，避免整页卸载与丢失结果。
- `knownToken: Readonly<Ref<string|null>>` 仅当前本机实际Bearer，不推断Cookie。只允许在明确查看/复制操作中使用，不默认公开。
- `updateSecurity(change): Promise<SecurityResult>`：change含两个必选认证开关与可选token/clear_token；返回`{outcome:'confirmed'|'unconfirmed'|'rejected',settings?}`。唯一共享凭据owner执行PUT、epoch隔离、凭据替换、canonical设置及auth/status回读；confirmed才可当保存成功。写前保留草稿，受理后清所有私有状态；旋转清旧CSRF。结果未知清凭据要求重新登录/读取，不重发PUT。
- `probe(): Promise<void>`、`login(token): Promise<boolean>`、`logout(): Promise<void>`
- `registerCleanup(fn): () => void`：会话替换、退出、失效、销毁时清理私有草稿/能力；返回取消注册函数。回调须同步、不抛错。
- `dispose()`：释放请求、回调和内存，不将刷新页面误作退出。

登录令牌和 CSRF 仅使用同源请求与 `sessionStorage`，不写永久 localStorage。存储受限时使用内存。Cookie 会话可恢复，Bearer 与 CSRF 按实际后端合同携带；登录返回 CSRF。`/auth/status` 与管理中间件采用相同优先级：保护模式存在非空 Bearer 时只认可该 Bearer，旧 Bearer 不因有效 Cookie 而被报告为已认证；无 Bearer 时才使用 Cookie。退出立即清空本机缓存和凭据，只有退出响应的 `message === 'Logged out successfully'` 才视为服务端确认；请求失败、空体/204 或其他 JSON 都显示“未确认”，不声称服务端已撤销。本标签页的退出锁防止随后的 probe 静默恢复未撤销 Cookie；限制存储时同一运行实例仍保留此锁。没有跨刷新内存持久化的承诺。

## Transport

`shared/api/transport.ts` 导出 `createApi(options)`、`Api`、`ApiError`、`StaleSessionError`、`RequestOptions`、`Credentials`。

```ts
const result = await api.get<MyResult>('/api/v1/example', {
  signal,
  params: { page: 1, page_size: 20 },
})
await api.patch<MyResult>('/api/v1/example/id', draft, {
  signal,
  headers: { 'If-Match': confirmedRevision },
})
```

- 方法：`get<T>(path, options?)`、`post<T>(path, body?, options?)`、`put<T>(path, body, options?)`、`patch<T>(path, body, options?)`、`delete<T>(path, options?)`。
- `RequestOptions`：`signal?: AbortSignal`；`params?: Record<string, string | number | boolean | null | undefined>`；`headers?: Partial<Record<'If-Match' | 'Idempotency-Key', string>>`；`responseType?: 'json' | 'text'`（默认 JSON）；DELETE可用`body?: unknown`传并发修订/批量命令，其余方法仍用body参数。JSON 写入体自动序列化；未提供体时不写入体。
- 只接受同源 `/api/v1/…`、`/healthz`、`/readyz`。禁止任意 URL、跨源及重定向；未来公开订阅下载若不属这些路径，必须建立明确、不继承管理员凭据的消费者，不放宽这个边界。
- `credentials: same-origin`；读取不发 CSRF，写入携带现有 CSRF；自动附加当前 Bearer 和请求 ID。没有全局写重试。
- 解包 `{ data: T }`，204 返回 `undefined`。调用者负责运行时领域形状校验（当前摘要只接受非负整数 total，缺失不会当 0）。
- `ApiError` 保留 `status`、`code`、格式限制的`requestId`。`details?.diagnostics`仅含有界code、枚举severity/target与非负excluded_count；不透传message、node ID、任意details/值或服务器正文。界面用i18n恢复提示；`QueryState`可显示请求标识便于定位。
- 会话 epoch 和 AbortSignal 在响应前后检查，过期成功/401 都不能污染新会话。当前私有请求的 401 触发会话失效；auth 端点错误由认证流程自行处理。
- 工厂接受 `fetcher` 与 credentials/onUnauthorized 注入，可用合成响应做行为测试，无需改全局 fetch。

## Query、事实与确认

`shared/query/client.ts` 导出 `createQueryClient()`、`bindQueryRecovery(client, canRead): cleanup`。bootstrap 安装真实 `VueQueryPlugin`。

默认：`staleTime=30s`、`gcTime=5min`、关闭自动 focus/reconnect refetch 与所有 interval；0/5xx 网络读失败最多重试一次，4xx/校验/取消/过期不重试；mutation 不重试。应用以一次合并的 visibility/online 恢复事件校正 active queries，不隐藏轮询，销毁时解绑。

```ts
const query = useQuery({
  queryKey: ['my-domain', 'list', filters, session.epoch],
  enabled: session.canRead,
  queryFn: ({ signal }) => api.get<Result>('/api/v1/example', { signal }),
})
```

- keys 必须包含影响结果的范围/筛选；会话 epoch 区分身份，失效时取消并清空缓存。
- `data` 是已确认事实；`isFetching/error` 是网络确认情况。不要因刷新失败清空已知事实，也不要把 `isFetching` 解释成后台业务作业。
- 后台检测/刷新活动未来由领域 active-job 查询管理，不能覆盖事实。停止轮询/监听属于域 owner 的卸载职责。
- `shared/api/mutationOutcome.ts`导出`classifyMutationFailure(error): 'rejected'|'unknown'`。仅真实ApiError的明确4xx拒绝（排除408/499及invalid_response/network_error）释放重新提交；2xx解析/形状失败、0/5xx、abort/stale/未知异常都可能已提交。只分类失败的写请求，不对受理后的GET失败反推写被拒绝；不包含重试/ID/领域状态机。
- mutations 后按业务合同做 canonical GET 再确认；不要凭本地草稿或按钮点击写“保存成功”。受理但回读失败是独立状态，只重试GET，不重复mutation；409保留草稿。网络写入结果不确定时先核对服务端状态，不自动重试。
- overview分别查询health/ready及五项总数，各项独立失败重试；规范化缓存仅保存total。健康必须`status === 'ok'`，就绪必须`ready === true`；空体/204不建立事实。
- exports实时交付严格等待独立export_mode与public_base_url的成功读取；失败不假默认公开/当前站点。Cookie-only保护模式也显式输入secret。导出下载使用独立fetch，不附加管理员Bearer/CSRF，`credentials:omit`、no-referrer、禁止重定向；不放宽管理transport路径。
- 冻结发布严格提交当前预览snapshot_id；回读同ID/digests/state后才可复制。丢失/损坏2xx响应按已知snapshot ID回读，不重放；缺失一次性capability/`token=active`不生成假链接。合法draft与GET未知分开显示，单次draft不证明先前请求永远不会提交。显式生成不同ID的新快照时保留旧ID+预览供重新核查；旧尝试若后来active可显式撤销。仅当前页面内存保存，会话cleanup/换target/卸载清除。
- copy成功/手工fallback和下载结果绑定同一delivery代次：mode/base读取中、失败、变化及链接/身份变化同步失效；即使saved base从显式当前站点变为空值、最终URL相同，也废弃旧复制结果。target切换同步清除私有交付状态；迟到Clipboard不能重现旧地址或成功提示。OS已完成的复制无法由页面撤回；页面仅防止晚结果继续显示/交付。

## 草稿入口

`shared/forms/useDraft<T>(empty, clone?)` 在组件 setup 使用；传入**不含服务器私密数据的空表单**，默认 clone 为 structuredClone(toRaw(value))，可接收 Vue 包装的 plain form。

- `value`：只读计算引用；`dirty`：与已确认基线的 JSON 值比较，适用于小型 plain form。
- `update(next)`：复制新值，必须显式调用，不直接修改 `value.value` 的嵌套属性。
- `reset(confirmed)`：显式加载 canonical GET 或用户确认的丢弃/重读，重设基线。不能 watch 每次后台查询后无条件 reset。
- 会话替换/失效、组件释放都清回 empty；查询缓存不保存草稿。复杂 YAML/并发修订在所属域实现，不扩成全局状态机。
- 编辑器可显式调用`useLeaveGuard(dirtyRef)`保护路由leave/update与beforeunload；query loading不触发，也不自动给每个useDraft安装重复保护。
- 内联编辑器使用`useInlineEditorFocus(openRef, fallbackGetter)`，把`heading`绑定到`tabindex="-1"`的编辑标题，并在打开时调用`enter(clickEvent)`。原生focus让长列表后的编辑器进入视口；关闭后在DOM更新完成时优先返回原触发按钮，若它因保存后的分类、搜索或分页而消失，或已隐藏、禁用、不可聚焦，则返回同工作区稳定的入口按钮。Rules与Groups分别提供新建规则、新建组按钮，保留当前筛选，不任意选择另一条记录。策略组列表隐藏而不卸载，以保留可用的原触发控件；草稿更新、语言或尺寸变化不重新抢焦点。

## 组件、外观与文案

- `UiButton.vue`：`type` 默认 button、`variant: primary | quiet`、`busy`、`disabled`。busy 禁用重复提交，保持布局槽位。
- `UiField.vue`：`label`、`modelValue`、`error?`；`update:modelValue`。自动 input ID、label、错误关联；输入原生属性传给 input。
- `QueryState.vue`：`pending`、`fetching`、`error`、`hasData`、`empty`，`retry` 事件与默认已知事实 slot。区分初次加载/刷新/失败但保留事实/真实空结果。
- `UiDialog.vue`：Reka `Dialog`，`v-model:open`、`title`、`description`，`trigger` slot 和内容 slot，`openAutoFocus(event)`可取消默认进入焦点，`closeAutoFocus(event)`供触发器不再可见时重定向焦点；使用真实 Portal、模态焦点、Esc、滚动锁，不自造 trap。
- `UiConfirm.vue`：open/update:open、title、description、busy?、confirmLabel?、confirm事件、内容slot；复用真实UiDialog，初始焦点落在可用的取消按钮，busy防重复确认。默认关闭焦点仍由Reka返回；Groups与Rules确认可选传入`returnFocus: { origin, fallback }`，以原生打开事件记住准确触发按钮，关闭时优先返回仍可用的原控件。正常删除回读移除原控件后回到同工作区新建入口；受理或未知结果仍待核对、业务动作保持禁用时，fallback改用现有回读按钮，不解除锁定或重复写入。Rules的`RuleWriteFeedback.readResultElement()`仅提供该按钮的当前原生元素，不执行读取或移动焦点。其他消费者不变。仅业务危险动作需要确认，不给每次读取加弹窗。
- `WorkspacePage.vue`：description、标题与内容slot；标题由route meta获取。业务页接通后移除了过期的全局“框架预览/尚未接入”标识；这不代表云测、独审或生产验收已完成。
- `tokens.css`：浅/深语义令牌、控件、状态、覆盖层。`app/style.css` 管布局/响应式。桌面216px、平板72px、手机五入口导航；无 viewport key、无 JS 内容 inset 测量。
- App 内 `ConfigProvider`：原生支持 `scrollbar-gutter: stable` 时关闭 ReKa 的额外 padding 补偿，避免双重留白；不支持时仍用 ReKa 补偿与滚动锁。
- `shared/ui/appearance.ts`：`createAppearance()`、`appearanceKey`、`useAppearance()`；返回preference/setTheme（`system | light | dark`）、navigation/setNavigation（`expanded | compact`）与dispose。导航偏好仅新key`csp.navigation`，不读旧UI key；同一provider驱动实际AppShell在>=1200px展开216px或紧凑72px，平板固定rail/手机dock不变。只改CSS class，不重挂路由/编辑器。存储受限仍可在内存切换；首个应用渲染前同步读取。theme head脚本与provider用同一偏好规则，首帧不依赖网络。
- `shared/i18n/index.ts`：`createAppI18n(initial?, catalog?)`、`persistLocale(locale)`、`Locale`；组件统一用 `useI18n().t()`。`app/catalog.ts`装配各域messages命名空间并由bootstrap注入，shared不反向导入域。中英key/插值通过实际catalog行为测试，不在模板插入双语分支。
- `PreferenceControls.vue`是真实语言/主题/桌面导航偏好控件，仅写本机偏好。业务新增key必须同步两语。

## 验证与当前限制

复用现有 Vitest discovery 和 Actions；**宿主机与本地 Docker 不运行测试、类型检查、构建**。云端执行现有 `npm ci`、`npm run type-check`、`npm test`、`npm run build`。本阶段只有 metadata-only lock 更新与源码/差异检查在宿主机运行。

`App.test.ts`、`App.dock.test.ts` 已改测实际 bootstrap；新增 route、transport、session、query、draft、状态及首帧偏好行为测试。`features/exports/ExportsPage.behavior.test.ts`通过真实bootstrap覆盖draft恢复、保留尝试核查/撤销和公开导出页面的迟到复制；测试已编写，尚待本次云端执行。旧领域/安全测试保留，`e2e/multidevice.test.ts` 暂时仍覆盖未引用的旧应用，不能当成新 UI 验收。真实 CSS 布局、对比度、触摸与软键盘仍需同 SHA 云端镜像隔离验收；JSDOM 不提供这些证据。
