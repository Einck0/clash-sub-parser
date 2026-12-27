# Frontend state model (no server schema migration)

权威实体由现有 API 提供：Subscription、节点及证据、PolicyGroup 与有序来源、规则与分类、DNS、链绑定、发布和服务设置。CAS 仅用于实际支持该语义的端点。节点响应增加 `network_class` 和未知原因 `network_class_reason`；策略集合条件使用 `values`，与单值 `value` 互斥。

读取状态区分加载、刷新、成功空集和错误；编辑器分开保存基线、当前草稿、校验结果、提交回执和读回确认。迟到结果不能覆盖新请求或新草稿。任务状态与健康三态分离。浏览器持久偏好仅明暗主题和语言； URL 只含非敏感查询和导航标识，多值用重复键。管理令牌、私密链接与草稿正文不写入 URL 或持久偏好。无新数据库表，无历史业务数据迁移，无自动导入或恢复生产 DNS。
