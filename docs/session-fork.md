# 会话分叉

状态：已实现（2026-12-13）。

## 1. 定义

分叉只复制对话，不碰工作区。分叉出的会话拿到原会话到分叉点为止的对话，之后在原会话的工作区里继续：

- **同一个文件夹**：原地工作的会话，就是项目文件夹；独立 worktree 的会话，就是原会话的 worktree；项目组会话，就是原会话的组工作区和其中每个成员。
- **同一条分支**：分叉不新建分支，两边的提交都在原会话的分支上。
- **文件保持现状**：从较早的一轮分叉（"从此处分叉"），对话截到那一轮，文件不回到那一轮。要把文件也退回去，用"从此处重新开始"里恢复代码的选项。

`ForkSessionRequest.workspace` 不再使用。

## 2. 为什么不复制工作区

分叉的用处是换个思路接着聊，或者换个模型试一下，对象是对话。复制工作区会带来另外的问题：要多一个 worktree 和一条分支，项目组还要逐个成员复制，根目录里不属于任何仓库的文件、分叉点之后才加入的成员也都要单独处理。需要文件隔离时，新开一个会话就有自己的工作区。

## 3. 共用工作区的规则

1. **同时运行**：两个会话可以同时在跑，与多个原地会话共用项目文件夹时一样，不加锁也不排队。它们改的是同一批文件。
2. **回退**：任一会话"从此处重新开始"并恢复代码时，恢复的是这个共用的文件夹，另一个会话也看得到。检查点仍按会话记录；分叉出的会话没有分叉点之前的检查点，那几轮不能恢复代码。
3. **改动与分支状态**：两边看到的是同一个工作区、同一条分支的状态和拉取请求。
4. **归属与清理**：worktree 属于为它创建的那个会话（文件夹以那个会话命名）。
   - 归档或删除分叉出的会话，不动这个 worktree。
   - 归档或删除原会话时，只要还有未归档的分叉在用，worktree 保留；储存空间里它记在原会话名下。
   - 手动释放和空闲自动释放同样跳过有分叉在用的 worktree，提示"a fork of this session works in this workspace"（`WORKSPACE_BLOCK_BUSY`）。
   - 都不再用以后，按原有规则释放：原会话被删除的，作为无主 worktree 由储存空间清理。
5. **释放后恢复**：worktree 被释放后，分叉出的会话下一轮在原来的位置、原来的分支上重新检出。

## 4. 实现

- `internal/kernel/engine.go`：`ForkSession` 复制原会话的 `WorkspaceStrategy`（文件夹、分支、成员、基线）；`prepareWorkspace` 对不属于本会话的 worktree 用 `PrepareWorktreeAt` 在原位置检出；`ownsWorktree` 判断归属，`WorktreeUsers` 列出还在用某个 worktree 的未归档会话；归档和删除据此决定是否清理。
- `internal/machine/workspace_storage.go`：`forkUsesWorktree` 拦住手动释放、自动释放和无主 worktree 的清理。
- 测试：`internal/kernel/fork_test.go`（单仓库：共用、归档与删除）、`internal/kernel/group_test.go`（项目组）、`internal/kernel/rewind_test.go`（从较早一轮分叉）、`internal/machine/workspace_storage_test.go` 的 `TestReleaseKeepsAForksWorktree`。

## 5. 未覆盖

- 把共用工作区的会话迁移到另一台环境：沿用现有迁移流程，没有为共用另作设计，也没有专门测试。项目组会话的迁移仍不支持（`docs/project-groups.md` P4）。
