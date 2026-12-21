# R1 书签审核域实现记录

> 分支：`feat/go/audit-workbench-v2`（从当前 `origin/main@068e527` 切出；它是卡面基线 `1c26d3f` 的后代，保留已合入的其他卡成果，不回退）。  
> 本次只实现 R1「范围 1：书签审核域」；R1 的独立举报页、权限细分、快捷键未实现，R2/R3/R4 范围未触碰。

## 1. 目标与侦察结论

让管理员在原有审核工作台直接处理用户提交的书签：查看待审/被举报书签、批量通过、按用户全部通过、拒绝并通知、复审下架/恢复，以及复审属实时复用既有封禁能力。

开工时核对到的现状：

- `k_admin/internal/kadmin/exam_file_audit.go` 的队列与操作只有 `file`、`ebook` 两套；`auditKindOf` 只识别 `ebook`，其余全部落到试卷。
- `FileAuditView.vue` 的 `activeKind` 只有 `exam | ebook`，统计卡片、筛选、分页、批量通过与复审弹窗都只有文件模型。
- `ptmj_bookmark` 的状态列是 `status`（0 待审 / 1 通过 / 2 拒绝或下架 / 3 被举报待复审），字段是标题、网址、描述、封面、科目、资源类型、合集，不能硬套 `examFileAuditItem`。
- `ptmj_bookmark_report.result` 为 0/1/2（待处理/属实/不属实）。旧的 `POST /datum/bookmarkReport/audit/:reportId` 判属实后只把书签留在状态 3，且不发通知；与新审核域语义不一致，本次收敛为同一个复审实现。

## 2. 后端实现

### 2.1 端点

全部挂在现有 `/api/exam-file-audit` 鉴权组下。查看复用 `system:file:audit:view`，写操作复用现有 `system:file:audit`；**未新增权限码、未改角色/菜单种子**。

| 方法 | 路径 | 请求 | 权限 |
| --- | --- | --- | --- |
| GET | `/api/exam-file-audit/bookmark/pending` | `page/pageSize/keyword/user/userId/resourceType` | `system:file:audit:view` |
| GET | `/api/exam-file-audit/bookmark/reported` | `page/pageSize/keyword/title/fileName` | `system:file:audit:view` |
| POST | `/api/exam-file-audit/bookmark/approve` | `{bookmarkIds:[...]}`，最多 200 个；兼容字段别名 `fileIds` | `system:file:audit` |
| POST | `/api/exam-file-audit/bookmark/approve-user` | `{userId}` | `system:file:audit` |
| POST | `/api/exam-file-audit/bookmark/reject` | `{bookmarkId,reason}`；兼容别名 `fileId` | `system:file:audit` |
| POST | `/api/exam-file-audit/bookmark/audit` | `{bookmarkId,decision,reason,banUser}`；兼容别名 `fileId` | `system:file:audit` |

- 待审队列只查 `ptmj_bookmark.status=0 AND del_flag=0`；被举报队列只查 `status=3 AND del_flag=0` 且 `LATERAL` 联查该书签最新一条 `ptmj_bookmark_report.result='0'`，没有 pending 举报的脏状态不入队。
- 分页壳复用 `examFileAuditPage`（`items/total/page/pageSize`）；行类型独立为 `examBookmarkAuditItem` / `examBookmarkAuditReportedItem`，不丢失书签字段。被举报行附带 `reportId/reportReason/reportResult/reportRemark/reporterId/reporterName/reportTime/reportUpdateBy/reportUpdateTime`，后续独立举报页可直接复用。
- 关键词支持 `keyword`，兼容 `title/fileName`；待审支持上传者 `user` 模糊与 `userId` 精确过滤、`resourceType` 精确过滤。被举报支持标题、网址、举报原因关键词。
- 列表查询失败只返回通用提示并记服务端日志；极端分页在 `pagination.Offset` 处返回 400，不泄露数据库原文。

### 2.2 状态流转

状态含义未改；复审针对书签整体，一次结论结清该书签全部 pending 举报。

| 场景 | 书签 | 举报单 | 用户通知 | 上传者 |
| --- | --- | --- | --- | --- |
| 待审通过（单条/批量/按用户全部） | `status 0→1`，`update_by=reviewer` | 不变 | 无 | 不变 |
| 待审拒绝（原因必填） | `status 0→2`，`update_by=reviewer` | 不变 | type-4，标题「您的书签《…》未通过审核」，content=原因 | 不变 |
| 举报复审 `reject`（属实） | `status 3→2` | 全部 pending → `result=1`，写 reviewer、原因、时间 | type-4，标题「您的书签《…》因举报属实已下架」，content=原因 | 默认不变；`banUser=true` 时复用 `examFileAuditBanUploader` 置 `ptmj_user.status='0'` |
| 举报复审 `approve`（不属实） | `status 3→1` | 全部 pending → `result=2`，写 reviewer、原因、时间 | 无 | 不变 |

校验：ID 必须为正；`decision` 仅 `approve | reject`；原因必填且不超过 500 字（与 `ptmj_bookmark_report.remark` 的 varchar(500) 对齐）；`banUser=true` 只能随 `reject`；非待审/非被举报状态返回 404，非法请求 400。

书签没有独立 reviewer 列，审核人写入 `ptmj_bookmark.update_by`，时间写 `update_time`；书签复核没有额外的树/排行缓存可失效，封禁分支自身刷新排行缓存。

### 2.3 单一复审状态机与旧入口

- 新工作台 `/exam-file-audit/bookmark/audit` 与旧 `/datum/bookmarkReport/audit/:reportId` 都调用 `examBookmarkAuditApplyReview`，没有第二套书签复审状态机。
- 旧入口保留原请求体（`result=1/2`、可选 `remark`）和原应答（`reportId/result`）；内部把 `1→reject`、`2→approve`，未填 `remark` 时用「审核结论：举报属实，书签已下架」或「审核结论：举报不属实，书签恢复上架」作为审计/通知原因。
- 因此旧入口的行为按 R1 统一语义收紧：属实改为真正下架 `status=2` 并通知；一次复审结清该书签全部 pending，再次审核已结案举报返回 409。相关旧回归断言已更新，不是为让测试变绿而放宽。

### 2.4 通知与审计

- 沿用 G-1 的 type-4 定向通知，不改通知类型，不写 Redis 会话键。书签 `material_id = bookmarkId + 2_000_000_000`，与试卷原始 ID、电子书的 `+1_000_000_000` 命名空间隔离，避免自增 ID 相同导致 `ON CONFLICT (material_id)` 吞通知。
- `ptmj_notification.title` 上限 200、书签标题上限 500，因此通知展示标题中的书名截到 180 字符加省略号，仅影响通知展示，不改书签原数据。
- 写操作由既有业务审计中间件记录操作人、路径、请求体（含对象 ID 与原因）、结果与时间；`datum_business_audit.go` 新增四个动作 `bookmark-approve / bookmark-approve-user / bookmark-reject / bookmark-audit`，`resource=exam-file-audit`，响应中的 `bookmarkId`、`bannedUserId` 作为 after 结果。GET 不入操作审计。

### 2.5 顺带修正的精确计数

前端「通过该用户全部」的确认文案原本用 `GET /pending?userId=…&pageSize=1` 取该用户待审数，但试卷/电子书后端忽略 `userId`，显示的是全局待审数。新增书签过滤时一并让三域 `pending` 都支持 `userId` 精确过滤，保证批量操作确认数字一致。

## 3. 管理端实现

- `api/kadmin/bookmarkAudit.ts`：独立书签类型、六个端点封装、`safeBookmarkURL`（只允许 http/https 在详情中成为可点击链接；原始 URL 仍以文本展示供审核）。
- `FileAuditView.vue`：
  - 域切换扩为「试卷资料 / 电子书 / 书签」三项；书签使用独立队列/分页/筛选状态，切域不串数据；
  - 四张统计卡片按当前域显示待审、被举报、本次已通过、本次已拒绝；
  - 待审 tab 支持关键词、上传用户、资源类型筛选，多选一键通过、清空选择、单条通过、拒绝、通过该用户全部；
  - 被举报 tab 展示标题/网址、上传用户、举报原因/举报人/时间；复审弹窗可切「不属实恢复 / 属实下架」，仅属实且勾选时提交 `banUser`；
  - 书签详情抽屉展示标题、网址、描述、上传者、资源类型、科目/合集、状态、时间、处置人、备注及举报信息；有审核权限时可从详情进入相同的通过/拒绝/复审弹窗；
  - 书签写操作成功后同时刷新待审与被举报队列；无操作权限仅显示查看/详情，不显示写按钮，并有只读提示。未改原文件/电子书视觉布局与组件库。
- Swagger 的 `docs.go/swagger.json/swagger.yaml` 由缓存中的 `swag v1.16.6` 重新生成，仅新增上述六条路径；未新增依赖，`go.mod/go.sum` 无改动。

## 4. 验收与证据（本机可重跑）

本机环境：Windows，Go 1.27.4；无 Docker、无可用 PostgreSQL/Redis/MinIO，故以下自动化结果均为单元/构建层，真库与截图见「未完成证据」。

```powershell
cd D:\PezMax-Go\k_admin
gofmt -w internal/kadmin/exam_file_audit.go internal/kadmin/exam_bookmark_audit_test.go internal/kadmin/exam_bookmark_audit_fake_test.go
go test ./internal/kadmin/... -count=1   # PASS，全部 kadmin 包 exit 0
go vet ./internal/kadmin/...             # PASS

cd D:\PezMax-Go\k_admin\admin-web
pnpm test:unit                            # 53 files / 387 tests passed（含新增 bookmarkAudit.test.ts 5 个）
pnpm -F @vben/web-antd run typecheck      # PASS
pnpm -F @vben/web-antd run build          # PASS，产物含 FileAuditView 46.07 kB 块
oxfmt --check apps/web-antd/src/api/kadmin/bookmarkAudit.ts apps/web-antd/src/api/kadmin/bookmarkAudit.test.ts apps/web-antd/src/views/kadmin/components/FileAuditView.vue  # PASS
```

说明：本机 `PATH` 无 corepack，用同一依赖树里的 pnpm CLI 等价执行；本地 Redis 26379 不可达，既有 `TestDatumBookmarkReportFlowAndAudit` 与文件审核 Redis 链路用例自动跳过，其余通过。

新增/强化的覆盖：

- 后端 `exam_bookmark_audit_test.go`：待审队列字段/过滤/分页/排除非待审；被举报队列需 status=3 且有 pending、联查最新举报、关键词；批量/按用户通过只迁移 0→1 且不重复；待审拒绝校验、通知、写操作人；复审属实结清全部 pending（保留历史已结案）、通知、不误封；复审不属实恢复且不通知；`approve+ban` 400 不改状态；属实封禁复用既有逻辑与 `bannedUserId`；业务审计描述、无 token 401、极端分页 400、数据库错误脱敏。
- 后端旧回归改为锁定新旧审核入口共用语义；精确 `userId` 计数覆盖试卷与电子书。
- 前端 `bookmarkAudit.test.ts`：待审筛选项与编码、被举报查询、六个写端点的 URL/方法和 body 字段、精确计数、危险 URL 方案降级为不可点击文本。

### 尚未完成的证据（不冒充已验收）

- 无真实 PostgreSQL/Redis/MinIO，未执行真实管理员 JWT 的「仅 view 403 / 审核员通过 / 主管封禁后下一请求 401」curl/psql 走查。
- 无浏览器实跑与截图/录屏；三域切换、弹窗与详情仅通过 vue-tsc、生产构建和 API 单测验证，尚未做人工视觉验收。
- 未提交 Git commit / PR，未修改 `bootstrap/permissions.go`、角色种子、生成器书签/文件页或 CI。

## 5. 不在本次范围（后续卡继续）

- R1 范围 2：`generated/bookmark_report`、`generated/report` 两个独立手写举报处理页；
- R1 范围 3：四档审核权限、旧码全权过渡、审核员/审核主管种子、按钮权限细分；
- R1 范围 4：列表/详情快捷键、下架/封号分开审计；
- R2 的资源/书签生成页与共享 `FilePreview`、R3 账号安全、R4 审计/排行榜/CI。
