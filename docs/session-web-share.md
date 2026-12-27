# 分享：把会话放到网页上给别人看

状态：方案已确认，四个阶段的代码都已写完（2026-12-24），未发布。交互原型见 [session-web-share-demo.html](session-web-share-demo.html)。

代码位置：本仓库是 `afc4e17e`，hermesh-cloud 是远端 `main` 的 `1de5869`。云端一侧的细节以 hermesh-cloud 的 `docs/published-sessions.md` 为准。

---

## 0. 摘要

- **内容放服务器。** 点「分享」时，会话所在的电脑生成一份只含对话的副本，拥有者的设备把它上传到 Hermesh Cloud。之后看网页不需要那台电脑在线。
- **服务器能读到内容。** 创建时明确提醒用户。没有分享的会话不受影响，仍然端到端加密。
- **一个固定链接** `https://hermesh.io/share/<id>`，两种权限：**指定的人**（默认，需要登录）和**所有人**（有链接就能打开）。
- **权限由服务器判断**，每次打开页面、每次读取一段内容或一张图片都重新检查。所以改权限不需要签名或 Touch ID，拥有者的任何设备都能操作。
- **内容切成小段存放**，加一份目录。会话再长，打开也快；更新时只传变了的部分（§6.2）。
- **没有内容选项**，所有人看到的一样。
- **停止分享就删除内容**，再次分享是新链接。

改动分三块：本仓库的协议、机器端和客户端；hermesh-cloud 的存储、接口、网页和邮件；隐私政策。

---

## 1. 和「协作」的关系

| | 协作（已有） | 分享（本文） |
|---|---|---|
| 对方在哪里看 | Hermesh 应用 | 网页 |
| 内容在哪里 | 拥有者的电脑，端到端加密 | Hermesh 服务器，服务器可读 |
| 是否实时 | 是 | 否，是某一刻的副本 |
| 谁判断权限 | 电脑，凭根密钥签名 | 服务器，凭账号 |
| 名单 | 协作者 | 查看者，和协作者互不影响 |

代码里协作已经占用了 `Share` 这个名字（`pkg/relay/shares.go`、`shares` 表、`/s`）。**界面上叫「分享」，代码里实体叫 `PublishedSession`，动作叫 `PublishSession` / `UnpublishSession`**，避免混淆。它和协作里已有的 `SharedSession` 相对：`SharedSession` 是别人邀请我协作的会话，是活的；`PublishedSession` 是发布出去给人看的会话，是一份副本。

不复用协作的 `shares` / `share_offers` 表：它们记录的是两个 `owner_id` 之间的签名授权，而网页的查看者可能只有网页账号，还没有 `owner_id`（`accounts.owner_id` 可以是 NULL）。查看者按 `account_id` 记录。

### 本期不做

实时更新、评论、内容选项、访问密码、有效期、访问统计、团队、Her 对话的分享、自建中继上的分享。

---

## 2. 关键决策

| # | 决策 | 理由 |
|---|---|---|
| P1 | 存副本，不从电脑实时读取 | 电脑会关机。实时读取还要让网页访客连到用户的电脑，暴露面大得多 |
| P2 | 服务器可读，链接里不带密钥 | 用户已定。限定名单靠服务器判断账号，链接里再放密钥只会增加「链接不完整就打不开」 |
| P3 | 副本由会话所在的电脑生成 | 完整历史和回复里的图片都在那里，拥有者的其他设备可能只有一部分 |
| P4 | 由发起操作的设备上传，走它和中心已有的连接 | 不给电脑新的上传权限，也不用新的上传地址。代价是在手机上分享时，图片会经过手机；图片有大小上限（§9） |
| P5 | 用白名单格式，不上传会话原始数据 | 原始数据里有命令输出、文件路径、思考过程和审批内容。白名单之外的东西根本不离开电脑 |
| P6 | 内容放单独的 R2 桶，Postgres 只放目录和权限 | 数据库备份保留约 35 天，且前 30 天锁定。内容进了数据库，停止分享后仍会留在备份里 |
| P7 | 网页放在 `hermesh.io/share/`，不用单独域名 | 登录 Cookie 只属于 `hermesh.io`。代价是网页渲染必须严格防脚本（§6.4） |
| P8 | 查看者按 `account_id` 记录；只填了邮箱的先记邮箱，对方打开时再绑定 | 有 Apple 隐藏邮箱的人对不上邮箱，可以走申请 |
| P9 | 对话切成不变的小段，加一份目录；不按轮存表，也不存成一个大文件 | 一个人发布、几乎只在末尾增加、很多人只读，用不上按行查询和修改。一个大文件则越长打开越慢，还要整份读进内存 |
| P10 | 按内容哈希去重，但只在同一个分享之内 | 更新时只传新内容，断了能接着传。跨分享或跨用户去重会让「停止就删除」很难做对，还可能被人用哈希试探某份内容是否存在 |

---

## 3. 整体流程

```text
创建 / 更新（由拥有者的设备发起）
  1. 设备 ──PreparePublish──────────▶ 中心      得到 publish_id、当前版本号、已有内容的哈希
  2. 设备 ──ExportPublishedSession──▶ 那台电脑  带上已有的哈希；电脑只返回缺的内容，最后返回目录
  3. 设备 ──PutPublishedObject──────▶ 中心      逐个上传缺的内容 → R2
  4. 设备 ──PublishSession──────────▶ 中心      提交目录；内容齐全且版本号没变，才切换

查看
  浏览器 ──▶ hermesh.io/share/<id> ──GetPublishedSession──▶ 中心   检查权限 → 返回目录
  浏览器 ──▶ /share-file/<id>/<sha256> ───────────────────▶ 中心   再次检查权限 → 返回一段对话或一张图片
```

- 电脑离线时不能创建或更新，提示「这台电脑在线后才能分享」。改权限、管理名单、停止分享都不需要电脑在线。
- 第 4 步之前，看的人看到的一直是完整的旧内容。中途失败也不变。
- 已经传好的内容保留一天，这期间重试会接着传。`PreparePublish` 不返回一小时内就要到期的，免得传到一半被清掉。
- 两台设备同时更新时，后提交的发现版本号变了，从第 1 步重来。更新途中分享被停止，则提示已停止，不会自动重新创建。

---

## 4. 副本里有什么

### 4.1 规则

| 会话里的内容 | 副本 |
|---|---|
| 人发的消息、引用 | 保留文字。协作者发的带昵称 |
| 消息的附件（图片和文件） | 不带内容，只写「附了 N 个附件」 |
| 回复、计划 | 保留 |
| 回复里的图片（`![]()`，PNG / JPEG / GIF / WebP） | 保留 |
| 回复里的链接 | 只保留 `http`、`https`、`mailto`；其余（本地文件、应用内链接）只留文字，去掉路径 |
| 提问和回答 | 保留。标记为保密的回答不带 |
| 命令、工具调用、文件改动 | 每段只写「运行了 N 条命令，改了 N 个文件」 |
| 命令输出、diff、思考过程、待办、审批、系统提示、和其他 agent 的消息、错误详情 | 不带 |
| 被打断或失败的一轮 | 保留已有内容，末尾写「这一轮没有完成」 |
| 正在运行、排队、已取消、已回退的一轮 | 不带 |

一轮都没有完成时不能分享。

Her 或其他 agent 发起的消息不带：Her 的转述可能含有用户和 Her 的私人对话。所以由 Her 发起的一轮，网页上只看到回复，看不到开头的要求。

**重启后回答的提问要特别处理。** 电脑重启后才回答时，答案会作为一条用户消息重新发给 agent，保密回答也在里面。副本去掉这种消息（按 `answersMessagePrefix` 识别），回答仍显示在提问里，保密的不显示。

回复正文是原样保留的。如果 agent 把密钥或路径直接写进了回复，它会出现在网页上。本期不做自动识别，因为漏判会让人误以为已经安全；靠创建时的提醒和「更新前页面不变」来控制。

### 4.2 格式

新增 `proto/hermesh/publish/v1/publish.proto`。一份副本由三种内容组成，每个都按未压缩内容的 sha256 标识：

| 种类 | 内容 | 数量 |
|---|---|---|
| 头 `head` | 格式版本、标题 | 1 |
| 段 `segment` | 连续的若干轮对话，约 256 KiB | 1 到多个 |
| 图片 `image` | 回复里的图片 | 0 到多个 |

- **头**：`format`、`title`。
- **段**：若干 `PublishedTurn`，以及本段用到的图片和宽高（WebP 不读宽高）。一轮由若干内容组成：人的消息、回复、提问和回答、做了多少事。被切开的一轮，后半标 `continued`。
- **目录** `PublishedManifest`：头、各段（按顺序）、各图片的 sha256，最后一轮的 id、已结束的轮数和生成时间。目录不是对象，每次都重新提交。

回复是 Markdown。图片的地址写成 `published-image:<sha256>`；后面是空的，表示这张图没有包含在内，网页在那里显示「图片未包含」。

标题和时间不写进段里，否则改个名就要重传第一段。

**切段规则**（固定，不能随意改）：

1. 从第一轮开始依次放入，放不下 256 KiB 时另起一段。
2. 只在两轮之间切。单独一轮就超过时，在这一轮的两条内容之间切，后半标 `continued`。
3. 不切断一条回复或消息，一条就超过 256 KiB 时独占一段。

因为从头开始切，新增对话只改变最后一段并在后面加段；回退只影响末尾几段。前面的段哈希不变，不用重传。电脑升级 Hermesh 后，生成的字节可能有变化，后果只是多传一次。

**格式升级**：分享会存在很久，那台电脑可能已经不在了，没法重新生成。所以格式只加字段，不改已有字段的含义；`format` 升级后，网页仍要能显示所有旧版本。

分享者的昵称和头像不写进副本，打开页面时由中心按账号读取，改名后立即一致。

### 4.3 机器端

`SessionService` 新增一个接口：

```proto
// 依次发图片、段、头，最后发目录。请求里带上已有的哈希（不再发）和中心给的上限。
// 仅拥有者可用。
rpc ExportPublishedSession(ExportPublishedSessionRequest)
    returns (stream ExportPublishedSessionResponse) {
  option (hermesh.options.v1.access) = ACCESS_WRITE;
}
```

- 写法参照同一服务里的 `ExportSessionRecords`（[migrate.go](../internal/kernel/migrate.go)）：流式返回，只有拥有者能调用。协作者、来访者和 agent 都不能调用。
- 内容从 `store.Projection` 生成，放在新文件 `internal/kernel/publish.go`。未知类型的条目一律不带，以后新增类型时默认安全。
- 图片复用 [files.go](../internal/kernel/files.go) 的读取：优先取那一轮结束时留存的版本（`pinTurnImages`）。**按「给协作者看」的规则读**（`showTo`，[files_shown.go](../internal/kernel/files_shown.go)），不按拥有者的规则，避免回复里随手写的路径带出对话没展示过的文件。
- 图片读不到或超过大小上限时，那个位置显示「图片未包含」，不让整个分享失败。
- 图片先于段生成：段里要写哪些图片没能包含。一次只读一张，不把全部图片放进内存。
- 旧版本的电脑没有这个接口，会返回 `Unimplemented`，客户端提示「请先更新这台电脑上的 Hermesh」。
- Her 对话直接拒绝。
- 链接和图片的改写在 `internal/kernel/publish_reply.go`，读法和应用一致，代码块和行内代码不动。
- 上限由中心在 `PreparePublish` 里给出，经设备传给电脑。以后调整上限不用升级电脑。

---

## 5. 拥有者一侧（本仓库）

### 5.1 中心接口

同一个 proto 文件里新增 `PublishService`，走拥有者设备和中心已有的连接：

| 接口 | 作用 |
|---|---|
| `PreparePublish(machine_id, session_id)` | 返回 `publish_id`、当前版本号和已有内容的哈希。第一次分享时先建一份草稿，草稿没有人能打开，一天后清理 |
| `PutPublishedObject(publish_id, kind, sha256, data)` | 上传一段对话、一张图片或头 |
| `PublishSession(publish_id, base_version, mode, manifest)` | 创建或更新。更新时忽略 `mode`，链接、权限和名单不变。缺内容时返回缺的哈希，版本号不符时要求重来 |
| `UnpublishSession(publish_id)` | 停止并删除 |
| `ListPublishedSessions()` | 我的全部分享，含名单和申请，不含草稿 |
| `SetPublishedSessionMode(publish_id, mode)` | 切换权限。切到「所有人」时关闭等待中的申请 |
| `AddPublishedSessionViewer(publish_id, email, locale)` | 添加查看者并发邮件 |
| `RemovePublishedSessionViewer(publish_id, viewer_id)` | 移除 |
| `AnswerPublishedSessionRequest(publish_id, viewer_id, allow)` | 允许或拒绝申请 |
| `MovePublishedSession(publish_id, machine_id, session_id)` | 会话迁移后，改记它在哪台电脑、叫什么 id |

一个会话同时只有一个分享。客户端用 `turn_count`（生成副本时已结束的轮数）判断要不要显示「更新」，因为会话列表里没有每一轮的 id：

- 现在已结束的轮数更多：显示「更新」和多了几轮。
- 更少：会话回退过，显示「更新」。
- 一样多，但最后一轮的开始时间晚于副本的生成时间：回退后又接着聊了，也显示「更新」。

### 5.2 中继核心（`pkg/relay`）

业务逻辑全部在 hermesh-cloud，中继只负责接通：

- `Config.Publish`：`PublishService` 的实现。为空时不挂载，`GetInfoResponse.publish_sessions`（字段 12）为 false，自建中继因此自然没有这个功能。应用在自建中继上仍显示入口，打开后说明分享需要官方服务（依据 `GetStatusResponse.self_hosted`，连上中继之前不为真）；官方服务没有配置存储时入口隐藏。
- `OwnerFrom(ctx)`：让实现方知道是哪个拥有者在调用。
- `PublishedSessionsChanged(ownerID)`：让该拥有者在各节点上的设备收到新列表。列表放在 `WatchOwner` 的 `OwnerUpdate.published_sessions`（字段 8），由中继调用 `ListPublishedSessions` 得到；取不到时只记日志，不影响其他列表。复用已有的 `EventLists`，不加新事件。
- 单次调用最大 11 MiB，够传一张 10 MiB 的图片。
- `Notify(ownerID, notice)`：把现有的 `notifyShare` 导出，用于申请查看的推送。

### 5.3 拥有者内核（`internal/owner`）

- 新文件 `publish.go`：按 §3 的四步创建和更新，边从电脑接收边上传；其余接口转发给中心。
- `LocalService` 增加对应接口；`WatchResponse` 增加 `published_sessions = 20`，桌面、iPhone 和 Android 共用。
- 会话生命周期：

| 发生了什么 | 分享怎么办 |
|---|---|
| 归档、改名 | 不变。新标题在下次更新时生效 |
| 分叉 | 新会话没有分享 |
| 删除会话 | 先停止分享，成功后再删除会话。删除确认里写明 |
| 移除电脑 | 中心一并停止这台电脑上会话的分享。否则页面还在，却没有地方管理 |
| 会话迁移到另一台电脑 | 分享保留，链接不变。迁移后会话的 id 会变，所以电脑和会话的 id 一起改（`MovePublishedSession`） |

  在应用里删除时，如果分享停不掉（例如没有网络），会话也不删，并说明原因。

  从命令行或其他途径删除会话时，靠同步到的 `DeletedSessionIds` 补停；它只在真正删除时出现。当时停不掉的会记下来，列表下次更新时再试。只有那台电脑自己能说它的会话被删了。

### 5.4 界面

按原型实现。桌面、iPhone 和 Android 的面板内容和文案相同：

- 会话的 ⋯ 菜单在「邀请协作…」下面加「分享…」。入口在 [SessionPage.tsx](../apps/desktop/src/renderer/src/SessionPage.tsx) 的菜单，侧边栏菜单保持同样顺序。
- 面板是一个新组件，不塞进现有的 `ShareSheet`。
- 申请查看出现在会话顶部的「已分享」标记上，也进「需要你」，和协作申请放在一起，否则不打开那个会话就不会发现。
- 只有会话的拥有者能看到「分享…」；中心没有这个能力时不显示。
- 文案五种语言：en、zh-CN、ja、ko、de。

---

## 6. hermesh-cloud 怎么改

那个仓库要求全英文。实现时在那边写一份 `docs/published-sessions.md`，内容取自本节。

### 6.1 数据库（`center/db.go` 末尾追加一条迁移）

```sql
CREATE TABLE published_sessions (
  publish_id TEXT PRIMARY KEY,         -- 22 位随机字符，也是链接里的 id
  owner_id TEXT NOT NULL REFERENCES owners(owner_id) ON DELETE CASCADE,
  machine_id TEXT NOT NULL,
  session_id TEXT NOT NULL,
  mode TEXT NOT NULL DEFAULT 'people' CHECK (mode IN ('people', 'public')),
  version BIGINT NOT NULL DEFAULT 0,   -- 0 = 草稿，还没有发布过
  head TEXT NOT NULL DEFAULT '',       -- 目录：头和各段的 sha256，段按顺序
  segments TEXT[] NOT NULL DEFAULT '{}',
  last_run_id TEXT NOT NULL DEFAULT '',
  turn_count INT NOT NULL DEFAULT 0,
  captured_at TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (owner_id, session_id)
);
CREATE TABLE published_objects (       -- R2 里的一个对象
  object_id TEXT PRIMARY KEY,          -- 随机，每次上传都是新的
  publish_id TEXT NOT NULL,            -- 不加外键：分享删掉后，靠这些行去删 R2
  owner_id TEXT NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('head', 'segment', 'image')),
  sha256 TEXT NOT NULL,
  bytes BIGINT NOT NULL,
  content_type TEXT NOT NULL DEFAULT '',
  stored BOOLEAN NOT NULL DEFAULT false,
  delete_after TIMESTAMPTZ             -- 使用中：NULL；刚上传：一天后；作废：立即
);
CREATE INDEX published_objects_by_hash ON published_objects(publish_id, sha256);
CREATE INDEX published_objects_by_owner ON published_objects(owner_id);
CREATE INDEX published_objects_due ON published_objects(delete_after) WHERE delete_after IS NOT NULL;
CREATE TABLE published_session_viewers (
  viewer_id TEXT PRIMARY KEY,          -- 给客户端用，不暴露 account_id
  publish_id TEXT NOT NULL REFERENCES published_sessions(publish_id) ON DELETE CASCADE,
  account_id TEXT REFERENCES accounts(account_id) ON DELETE CASCADE,
  email TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL CHECK (state IN ('added', 'asked', 'declined')),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_viewed_at TIMESTAMPTZ,
  UNIQUE (publish_id, account_id)
);
CREATE UNIQUE INDEX published_session_viewers_email
  ON published_session_viewers(publish_id, lower(email)) WHERE email <> '';

CREATE FUNCTION published_session_gone() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  UPDATE published_objects SET delete_after = now() WHERE publish_id = OLD.publish_id;
  RETURN OLD;
END $$;
CREATE TRIGGER published_session_gone AFTER DELETE ON published_sessions
  FOR EACH ROW EXECUTE FUNCTION published_session_gone();
```

触发器保证停止分享、账号删除、重新开始、从设备抹掉一切，**无论从哪条路径删掉行，内容都会进入删除队列**，不需要每条路径各写一遍。

标题不进数据库，只在 R2 的头里。数据库里只有哈希、大小、权限和名单。

### 6.2 内容存储

- 新建私有 R2 桶（例如 `hermesh-cloud-published`），不设锁定和保留，用只能访问这个桶的密钥。不能放进现有的 `hermesh-cloud-backup`，它有 30 天锁定。
- 对象的键是 `<publish_id>/<object_id>`。**不直接用哈希做键**：同一份内容刚被作废又重新上传时，迟到的删除会误删新的那份。
- 头和段由中心用 gzip 压缩后存放，图片原样存放。
- 用 `aws-sdk-go-v2/service/s3` 访问。仓库已经在用同一套 SDK 发邮件，只多一个模块。
- 配置：桶名、地址和密钥。**没有配置时 `Config.Publish` 为空，整个功能不出现**，这也是上线和紧急关闭的开关。关闭只是隐藏入口和停止访问，不删数据。

**上传**（`PutPublishedObject`）：先插入一行，`delete_after` 为一天后 → 写 R2 → 标记 `stored`。任何一步中断，都有一行记录能把它清掉。

**发布**（`PublishSession`），在一个事务里：

1. 锁住分享这一行，核对 `base_version`。
2. 目录里的每个哈希都要有一个 `stored` 且未到期的对象，把它的 `delete_after` 设为 NULL；缺了就返回缺的哈希，不改任何东西。
3. 写入新目录，版本号加一。
4. 这个分享的其余对象，`delete_after` 设为现在。

**删除**：事务提交后立即删；失败的由 `Sweep` 按 `delete_after` 重试，先删 R2 再删行。到期的对象不能再被发布选中，所以不会和发布冲突。`Sweep` 同时清理超过一天的草稿。

**内存**：中心每个节点上限是 512 MB。下载边读边发；上传一次一个对象，全节点同时处理的数量设上限。整份会话从不同时进内存。

### 6.3 接口

**拥有者一侧**：实现 `PublishService`（`center/publish.go`）。每个调用都带 `owner_id` 条件，别人的 `publish_id` 一律当作不存在。上传时核对 sha256，确认头和段能按格式解析，图片按文件头确认类型。

**查看者一侧**：`console.proto` 新增 `PublishedViewService`，用网页登录 Cookie：

| 接口 | 返回 |
|---|---|
| `GetPublishedSession(publish_id)` | 分享者、标题、版本号、时间和各段的哈希与大小，或者四种状态之一：需要登录、可以申请、已申请、申请没有通过 |
| `RequestPublishedSessionAccess(publish_id)` | 提交申请 |
| `GetPublishedSessionPreview(publish_id)` | 仅供网页服务端生成标题；只有「所有人」模式返回标题 |

判断顺序：

```text
不存在、已停止或还是草稿      → 「这个链接已失效」（不区分）
模式是「所有人」              → 返回内容
没有登录                      → 需要登录
账号的 owner_id 是拥有者      → 返回内容
名单里有这个 account_id       → 返回内容
名单里有这个账号的已验证邮箱  → 绑定 account_id，返回内容
其他                          → 可以申请 / 已申请 / 没有通过，不带标题和分享者
```

- 已验证邮箱取 `identities` 里 `email_verified` 的邮箱和 `accounts.email`。
- 名单给拥有者看时，只填了邮箱、对方还没打开过的，只返回邮箱，不返回昵称和头像，免得被用来试探某个邮箱有没有注册。
- 申请给拥有者看时，带昵称、头像、登录方式和打码后的邮箱（`maskEmail` 已有）。
- 被拒绝后不能对同一个页面再申请，拥有者仍可以用邮箱添加对方。
- `RequestPublishedSessionAccess` 走现有的 `checkOrigin`。

**读取内容**：`GET /share-file/<publish_id>/<sha256>`，段和图片共用这一个入口，执行同样的判断。

- 只返回当前版本在用的对象。更新或停止后，旧内容的地址立即失效，不用等 R2 删完。知道哈希也绕不过权限。
- 段返回 `application/octet-stream`，直接发 R2 里压缩好的内容并标明 `Content-Encoding: gzip`；图片返回四种类型之一。
- 都带 `nosniff`、`Content-Security-Policy: default-src 'none'; sandbox`、`Cross-Origin-Resource-Policy: same-origin`；`no-store` 已由 `securityHeaders` 统一加上。
- 现有的 `tokenAccount` 每次都会更新登录会话的时间，这个入口改用只读查询，避免打开一次写几十次数据库。最近查看时间只在 `GetPublishedSession` 里更新。

### 6.4 网页（`web/console`）

- 新页面 `src/app/(console)/share/[id]/page.tsx`。这个目录已经是 `noindex`。服务端只生成标题和预览，目录和正文由浏览器带 Cookie 请求。
- **长会话**：先取第一段并显示，其余的在后台按顺序取，不用翻页。每段的容器加 `content-visibility: auto`，屏幕外的不参与排版。全部取完后，浏览器的页内搜索才能搜到全文。图片滚动到附近才加载，按段里写的宽高先留出位置。
- **打开期间分享被更新**：回到标签页时，或者取某一段、某张图片得到「不存在」时，重新取目录。版本变了，就保留开头相同的段，只替换从第一个不同处开始的部分，阅读位置不动。一直停在页面上的，刷新后看到新内容，不做实时推送。
- **打开期间失去权限**：同样在上面两个时机发现，清掉正文，换成对应的提示。
- 等待同意时，页面可见期间每 10 秒查一次，同意后自动打开。
- **渲染**：用 `react-markdown` 和 `remark-gfm`，不启用 HTML。链接只允许 `http`、`https`、`mailto`，加 `rel="noopener noreferrer nofollow ugc"`。外部图片不加载，显示成链接。公式和 Mermaid 图本期显示源码。
- **CSP**：现有策略允许 `'unsafe-inline'` 脚本，而这个页面显示的是任何用户都能写的内容，又和登录 Cookie 同源。所以在 `src/proxy.ts` 里给 `/share/` 单独加一条基于 nonce 的脚本策略。两条策略同时生效，浏览器取更严的结果。`proxy.ts` 现在只处理首页和法律页的语言跳转，要分开判断。
- **登录后回到页面**：三处白名单都要加 `^/share/[0-9A-Za-z]{22}$`：`src/lib/auth.ts` 的 `safeNext`、同文件的 `afterSignIn`、`center/oauth.go` 的 `safeNext`。漏了 `afterSignIn`，新注册的人会被带去「添加电脑」的引导页，看不到分享。
- 不复用 `packages/core`：副本已经是整理好的结构，网页只需要渲染，不用把整套会话逻辑搬进来。
- `next.config.ts` 增加 `/share-file/` 的开发环境转发。文案五种语言：en、zh、ja、ko、de。

### 6.5 nginx

`deploy/prod/nginx/hermesh-cloud.conf` 增加 `location /share-file/`，转到中心，用单独的限流区。长会话和图片多的页面会连续发出很多请求，不能和现有接口的 20 次/秒共用。网页端同时最多取 4 个。`/share/` 走现有的 `location /`，接口走现有的 `/hermesh.cloud.v1.`，都不用改。

### 6.6 邮件和推送

| 时机 | 发给谁 | 方式 |
|---|---|---|
| 用邮箱添加查看者 | 对方 | 邮件 |
| 有人申请查看 | 拥有者 | 应用内「需要你」；手机推送 |
| 申请通过 | 申请人（有已验证邮箱时） | 邮件 |

- 邮件复用 `center/invites.go` 的发送域名、每日上限、退订、拒收和投诉熔断，和协作邀请**合并计数**。把其中的检查和记录抽成两处共用的函数。
- 邮件只写谁分享了一个会话和链接，不写会话标题。
- 对方拒收时不告诉拥有者（与协作邀请一致）。邮件整体暂停时，名单照常添加，提示用户自己把链接发给对方。
- 推送新增 `Notice.kind = "publish_request"`。旧版手机应用不认识它：iPhone 保留通用的提醒文字，点开进入那个会话。这不影响使用，所以不需要等手机版本。Android 应用还没有推送，只在应用内「需要你」里出现。

### 6.7 清理、导出和恢复

| 情况 | 处理 |
|---|---|
| 重新开始、从设备抹掉一切 | `forgetOwner` 删除 `owners` 行，级联删除分享，触发器安排删除内容 |
| 删除账号 | `purge-account.sql` 同样会删 `owners`。另外补删 `published_session_viewers` 中只记了该账号邮箱的行 |
| 移除电脑 | 移除时删除该 `machine_id` 的分享 |
| 导出账号数据 | `export-account.sql` 增加自己的分享和名单 |
| **从数据库备份恢复** | 备份不包含这三张表。恢复后没有任何分享，清空桶，用户需要重新分享 |

最后一条是有意的取舍：旧的名单和权限一旦恢复，可能让已经移除的人、已经改回「指定的人」的页面重新可见。恢复很少发生，宁可链接失效。写进 `deploy/prod/README.md` 的恢复步骤。

运营处理：增加一个命令，按 `publish_id` 停止某个分享。页面上不放举报按钮，联系方式沿用法律页里的支持邮箱。

### 6.8 两个节点

不需要改 `center/cluster`。状态都在 Postgres 和 R2，没有内存缓存，任一节点都能处理。迁移只新增表，滚动发布时旧节点不受影响。等两个节点都是新版本后，再加上桶的配置打开功能。

---

## 7. 隐私政策

现在的政策写着 Hermesh「从不读取或存储你的代码、提示词、会话输出」。**功能对外开放前必须先改**，中英文及其他语言同步：

- 新增例外：你主动分享为网页的会话，其对话和回复里的图片以服务器可读的形式保存，直到你停止分享。写法参照已有的托管 MCP 例外。
- 说明保存什么：内容、名单里的邮箱、申请人的账号、最近查看时间。
- 说明删除：停止分享后立即删除，失败会自动重试；数据库备份不含这个功能的任何数据。
- 页面描述里的「zero content storage」和首页的「All end-to-end encrypted」一类说法逐条核对。
- 同步更新 cloud 的 `docs/privacy-review.md` 和 `docs/hosted-account-deletion.md`。

---

## 8. 风险

| 风险 | 处理 |
|---|---|
| 猜链接 | 22 位随机字符，约 128 位；不存在和已停止的结果一样 |
| 「所有人」链接被转发 | 切换时确认并说明；随时能切回或停止 |
| 服务器或 R2 被攻破 | 已分享的内容会泄露，这是「服务器可读」的代价，创建时已提醒。未分享的会话不受影响 |
| 回复里含有密钥 | 命令输出和 diff 不带，但回复正文原样保留（§4.1） |
| 分享的内容里藏脚本，盗用查看者的登录 | 不渲染 HTML、限制链接协议、nonce CSP、图片按文件头校验、不支持 SVG |
| 用 `hermesh.io` 做钓鱼页 | 页面始终有 Hermesh 顶栏和分享者昵称；链接加 `nofollow ugc`；运营可停止 |
| 借分享群发邮件 | 和协作邀请合并计数、固定模板、退订 |
| 拥有者的设备被盗 | 能分享会话；但它本来就能读到这些会话。移除设备后不能再操作 |
| 已经打开的页面 | 回到标签页或刷新后失效；看过、保存过的收不回，界面上写明 |

---

## 9. 初始上限

上线后按实际用量调整，都放在中心一侧。

| 项目 | 上限 |
|---|---|
| 一份副本的文字 | 32 MiB（未压缩） |
| 一段 | 目标 256 KiB；单条内容特别长时最多 4 MiB |
| 单张图片 | 10 MiB（与机器端现有的 `maxFileImage` 相同） |
| 一个页面的图片 | 200 张，共 200 MiB |
| 一个账号 | 200 个分享，共 2 GiB |
| 一个页面的名单 | 200 人；等待中的申请 50 个 |

文字超限时不能分享，并说明原因，不会悄悄截断；图片超限时，多出的显示「图片未包含」。

文字很少会碰到上限：抽查一台电脑上的 27 个 Claude Code 会话，最长的原始记录 38 MB，其中对话文字只有 282 KB，gzip 后 91 KB。那不是 Hermesh 的数据，只作量级参考。图片的大小没有统计。

---

## 10. 实施顺序

| 阶段 | 内容 | 完成标准 |
|---|---|---|
| M1 协议和副本 | `publish.proto`、机器端 `ExportPublishedSession`、中继接入点 | 用含各类条目的会话做测试：副本里没有命令输出、路径链接、思考、保密回答和未知类型；末尾加一轮后，前面的段哈希不变 |
| M2 云端 | 迁移、R2、两组接口、清理、`/share/` 页面、nginx | 两种权限的端到端测试通过；停止、抹掉、删除账号后 R2 中没有残留 |
| M3 桌面 | 菜单、面板、「需要你」、邮件 | 按原型走完整流程，真实浏览器打开 |
| M4 手机 | iPhone 和 Android 面板、申请推送 | 真机创建和处理申请 |

发布顺序：隐私政策 → 云端代码（不配置桶，功能不出现）→ 桌面版本 → 配置桶，正式打开 → 手机。客户端按中心的能力决定是否显示入口，先后错开也不会出错。

### 必须有的测试

1. **权限矩阵**：未登录、陌生账号、名单邮箱、已绑定账号、已移除、已拒绝、拥有者 × 两种模式 × 目录、段和图片。`/share-file/` 单独测，不能只测页面。
2. **不泄露**：没有权限时，响应和网页源码里没有标题和分享者。
3. **立即生效**：移除、切回「指定的人」、停止之后，下一次请求就被拒绝；在另一个节点上请求也一样。
4. **脚本**：回复里放 `<script>`、`javascript:` 链接、伪装成图片的 HTML 和 SVG，浏览器都不执行。
5. **登录返回**：每种登录方式，以及没有电脑的新账号，登录后都回到分享页。
6. **更新**：上传中断时旧内容不变，重试只传剩下的；加一轮后只上传最后的段和新图片；更新成功后，不再使用的内容地址失效，R2 中也被删除。
7. **同时操作**：两台设备同时更新，结果是其中一份完整的内容；更新途中停止分享，不会留下内容。
8. **打开着的页面**：分享被更新后，回到标签页看到新内容，新旧不混，阅读位置不变。
9. **长会话**：用接近 32 MiB 的会话测试，第一屏不等全部取完，中心内存不随会话变长而上涨。
10. **旧版本**：旧电脑、旧中心上没有报错界面；自建中继上打开入口，看到的是需要官方服务的说明。

---

## 11. 已确认

1. 消息里的附件不公开，只写数量。
2. 删除会话或移除电脑时，分享一并停止。
