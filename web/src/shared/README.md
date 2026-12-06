# 新前端共享层（CSP 011）

这是 `src/main.ts → app/bootstrap.ts → app/Application.vue` 实际使用的基础层，不是旧 `App.vue` 的适配层。当前交付是**全站框架**；业务 CRUD、运行中检测、预览与发布流程后续逐域实现。页面的“后续阶段完善”不是已完成业务能力。

## 依赖方向与装配

- `app/` 负责实例生命周期、路由、导航、provider 与会话协调。
- `features/<domain>/` 负责该域的读写合同、query keys、草稿与页面；只依赖 `shared/` 或其他域明确提供的组件/查询。本阶段 `ProbeCapabilities.vue` 是节点与设置共用的能力结构，不是检测运行引擎。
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
- `pending`、`epoch`、`canRead`；只有 `canRead` 为 true 才启用私有查询。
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
- `RequestOptions`：`signal?: AbortSignal`；`params?: Record<string, string | number | boolean | null | undefined>`；`headers?: Partial<Record<'If-Match' | 'Idempotency-Key', string>>`；`responseType?: 'json' | 'text'`（默认 JSON）。JSON 写入体自动序列化；未提供体时不写入体。
- 只接受同源 `/api/v1/…`、`/healthz`、`/readyz`。禁止任意 URL、跨源及重定向；未来公开订阅下载若不属这些路径，必须建立明确、不继承管理员凭据的消费者，不放宽这个边界。
- `credentials: same-origin`；读取不发 CSRF，写入携带现有 CSRF；自动附加当前 Bearer 和请求 ID。没有全局写重试。
- 解包 `{ data: T }`，204 返回 `undefined`。调用者负责运行时领域形状校验（当前摘要只接受非负整数 total，缺失不会当 0）。
- `ApiError` 保留 `status`、`code`、`requestId`。`details` 当前固定为 `undefined`，不透传潜在含密正文；界面用 i18n 的恢复提示，不直接渲染 `error.message`。未来领域校验如需细节，应增加按合同审查的白名单解析，不全量透传。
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
- mutations 后按业务合同做 canonical GET 再确认；不要凭本地草稿或按钮点击写“保存成功”。本阶段除登录/退出外没有业务 mutation。
- 当前真实读消费者仅为 overview 健康接口、sources/nodes 总数。健康响应解包后必须满足 `status === 'ok'`；空体/204 或任意其他 JSON 都是未确认，不建立“服务可访问”事实。后两者只缓存规范化的 total，不缓存响应里的完整来源/节点记录。

## 草稿入口

`shared/forms/useDraft<T>(empty, clone?)` 在组件 setup 使用；传入**不含服务器私密数据的空表单**，默认 clone 为 structuredClone(toRaw(value))，可接收 Vue 包装的 plain form。

- `value`：只读计算引用；`dirty`：与已确认基线的 JSON 值比较，适用于小型 plain form。
- `update(next)`：复制新值，必须显式调用，不直接修改 `value.value` 的嵌套属性。
- `reset(confirmed)`：显式加载 canonical GET 或用户确认的丢弃/重读，重设基线。不能 watch 每次后台查询后无条件 reset。
- 会话替换/失效、组件释放都清回 empty；查询缓存不保存草稿。复杂 YAML/并发修订在所属域实现，不扩成全局状态机。

## 组件、外观与文案

- `UiButton.vue`：`type` 默认 button、`variant: primary | quiet`、`busy`、`disabled`。busy 禁用重复提交，保持布局槽位。
- `UiField.vue`：`label`、`modelValue`、`error?`；`update:modelValue`。自动 input ID、label、错误关联；输入原生属性传给 input。
- `QueryState.vue`：`pending`、`fetching`、`error`、`hasData`、`empty`，`retry` 事件与默认已知事实 slot。区分初次加载/刷新/失败但保留事实/真实空结果。
- `UiDialog.vue`：Reka `Dialog`，`v-model:open`、`title`、`description`，`trigger` slot 和内容 slot，`closeAutoFocus(event)` 供触发器不再可见时重定向焦点；使用真实 Portal、模态焦点、Esc、滚动锁，不自造 trap。
- `WorkspacePage.vue`：description；标题由 route meta 获取；当前框架阶段标识与内容 slot。
- `PlannedSection.vue`：title/description/slot；明确未实现业务区块，不能拿它代替数据空状态或可用操作。
- `tokens.css`：浅/深语义令牌、控件、状态、覆盖层。`app/style.css` 管布局/响应式。桌面216px、平板72px、手机五入口导航；无 viewport key、无 JS 内容 inset 测量。
- App 内 `ConfigProvider`：原生支持 `scrollbar-gutter: stable` 时关闭 ReKa 的额外 padding 补偿，避免双重留白；不支持时仍用 ReKa 补偿与滚动锁。
- `shared/ui/appearance.ts`：`createAppearance()`、`appearanceKey`、`useAppearance()`；返回 preference/setTheme/dispose；`system | light | dark`。head 脚本与 provider 用同一偏好规则，首帧不依赖异步字体/网络。
- `shared/i18n/index.ts`：`createAppI18n(initial?)`、`persistLocale(locale)`、`Locale`；组件统一用 `useI18n().t()`。`messages.ts` 的 zh/en key 结构静态约束且有行为覆盖，不在模板插入双语分支。
- `PreferenceControls.vue` 是真实语言/主题控件，仅写本机偏好。业务新增 key 时必须同步两语。

## 验证与当前限制

复用现有 Vitest discovery 和 Actions；**宿主机与本地 Docker 不运行测试、类型检查、构建**。云端执行现有 `npm ci`、`npm run type-check`、`npm test`、`npm run build`。本阶段只有 metadata-only lock 更新与源码/差异检查在宿主机运行。

`App.test.ts`、`App.dock.test.ts` 已改测实际 bootstrap；新增 route、transport、session、query、draft、状态及首帧偏好行为测试。旧领域/安全测试保留，`e2e/multidevice.test.ts` 暂时仍覆盖未引用的旧应用，不能当成新 UI 验收。真实 CSS 布局、对比度、触摸与软键盘仍需同 SHA 云端镜像隔离验收；JSDOM 不提供这些证据。
