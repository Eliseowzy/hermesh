# Her Pilot · macOS 14+

Her Pilot 用一个全双工实时模型操作这台 Mac：屏幕画面和你的语音持续流入同一个会话，模型直接看画面、给出鼠标和键盘动作，Pilot 在本机执行。不翻译屏幕，不规定操作路径，也不预设业务工具。

## 从 Hermesh 启动

在「设置 → 探索」启用 Her Pilot。点「配置」打开原生设置，默认使用 Qwen Omni Realtime（`qwen3.8-omni-flash-realtime`），也可以选 OpenAI Realtime 或 Gemini Live。千问只需 API Key 和地域，业务空间 ID 可选。「测试连接」只发一条合成文字，可能产生费用。保存后点主窗口左下角账号旁的 Pilot 图标打开助手。未启用时仅能配置和测试。禁用会结束进程并保留配置。

- 在输入条输入目标并按回车，或点麦克风说出目标。首次运行会说明 Pilot 将看到屏幕并操作鼠标键盘，同意后开始，右键菜单可撤销。需要辅助功能与屏幕录制权限。
- 任务进行中，Pilot 每步把当前显示器的画面发给模型（长边 1280，JPEG），等待模型时画面有变化会按 1.5 秒间隔最多补发 2 帧。密码、钥匙串访问和系统设置的窗口不会出现在画面中。
- 模型可以点击、双击、右键、拖动、输入文字、按键和快捷键、滚动、打开应用和等待。所有合成事件都带有 Pilot 标记。
- 任务中可以随时点麦克风补充或修改要求，语音会并入下一步，不会打断正在执行的动作。
- 你挪动鼠标不会打断任务；Pilot 会在操作时暂存你的光标位置，你移回鼠标时交还控制权并重新确认画面。点击、滚轮、按键或双按 Esc 可随时接管并停止，停止时自动释放按住的键鼠状态。屏幕四周的彩色描边表示 Pilot 正在操作。
- 发送消息、发布、下单付款、删除、登录、同意条款、下载安装之前，模型会在面板里提问。可以点「允许」「不允许」，也可以直接输入回复。等待回复的时间不计入时长。
- 本机只守三条硬底线：不向密码框或安全输入打字；不发送退出应用、强制退出或注销的快捷键；不打开终端、系统设置、钥匙串访问和密码。被拒绝的动作会把原因告诉模型。
- 每个任务默认最多 10 分钟，可在右键菜单改为 5 或 20 分钟。另有 100 步的失控保护。
- 任务结束时，结果卡片显示在屏幕右侧，可拖动位置；点 × 关闭，下一个任务开始或双按 Esc 时也会关闭。

## 运行历史

空闲时点击输入条右侧的时钟，或右键输入条选择「运行历史」。右上角的「记录运行历史」默认关闭。开启后，新任务的指令、模型回复、操作参数、执行回执和已发送的屏幕截图会保存在本机。语音仅标记为事件，不保存原始音频。关闭开关后停止记录新任务，已有记录仍可逐条删除。

左侧选任务，右侧选事件，中间用「上一步」「下一步」或左右方向键查看画面。圆圈表示模型给出的目标位置，多个动作可能共用同一帧。回放不会再次操作电脑。执行回执表示动作的执行情况，实际效果请对照后续画面。

点击「导出」选择目录，生成含 `run.json` 和 JPEG 的文件夹。每个事件的 `elapsed` 是相对开始时间的秒数，`frame` 是截图文件名，`point` 以左上角为原点，两轴范围均为 0–1000。截图和文本可能包含敏感内容，分享前请检查。

历史位于 `~/Library/Application Support/Her Pilot/History/`。启动 Pilot、打开历史页和开始记录新任务时会清理超过 7 天的记录。导出的副本独立保留。

## 开发验证

桌面端 macOS 构建把助手放入 `Contents/Helpers/Her Pilot.app`。它由 Electron 通过管道启动，不独立双击运行。开发模式下先在仓库根目录运行以下命令。

```sh
(cd apps/pilot/macos && swift test && ./build.sh .build/assistant)
"apps/pilot/macos/.build/assistant/Her Pilot.app/Contents/MacOS/PilotAssistant" --panel-test
go test -v ./e2e -run '^TestDesktop$/^pilot$' -count=1 -timeout 12m
```

`swift test` 用模拟会话、模拟执行器和模拟截屏覆盖完整的任务循环，不连接真实服务。

在已获得辅助功能与屏幕录制权限的本机图形会话中，运行 `(cd apps/pilot/macos && Tests/Interaction/run.sh)`。它启动一个临时窗口，用真实 CGEvent 验证点击、中文输入、`cmd+a`、回车和滚动，确认 `cmd+q` 被拒绝，并用全局事件监听确认 Pilot 发出的事件都带有标记。运行期间约 5 秒内请勿操作鼠标键盘。

真实端到端验证会实际操作这台 Mac，不在 CI 中运行：

```sh
cd apps/pilot/macos
DASHSCOPE_API_KEY=... Tests/Live/run.sh "搜索5条今日新闻总结成摘要给我"
PILOT_SERVICE=openai OPENAI_API_KEY=... PILOT_TRACE_DIR=/tmp/pilot-traces Tests/Live/run.sh "找一下阿里巴巴云计算的新闻"
PILOT_SERVICE=gemini GEMINI_API_KEY=... PILOT_TRACE_DIR=/tmp/pilot-traces Tests/Live/run.sh "找一下阿里巴巴云计算的新闻"
```
