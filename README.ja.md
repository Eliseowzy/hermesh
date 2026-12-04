<p align="center">
  <a href="https://hermesh.io">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
      <img src="docs/assets/logo-light.svg" alt="Hermesh" height="44">
    </picture>
  </a>
</p>

<h1 align="center">知性を指先に。<br>結果があなたのもとへ。</h1>

<p align="center">
  <b>モデルはもう十分に賢い。足りないのは、あなたの注意力です。</b><br>
  <b>Hermesh</b> の <b>Her</b> は、セッションを管理し、プロジェクトを見守り、タスクを結果までやり遂げ、あなたの判断が必要なときだけ声をかけます。オープンソースで、自分のコンピュータ上で動作し、普段使っている Claude Code や Codex など十数種類のエージェントを動かします。
</p>

<p align="center">
  <a href="https://github.com/hermeshai/hermesh/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/hermeshai/hermesh?include_prereleases&sort=semver&label=release&color=3D5BFF"></a>
  <a href="https://github.com/hermeshai/hermesh/stargazers"><img alt="GitHub stars" src="https://img.shields.io/github/stars/hermeshai/hermesh?label=stars&color=3D5BFF"></a>
  <a href="https://github.com/hermeshai/hermesh/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/hermeshai/hermesh/actions/workflows/ci.yml/badge.svg"></a>
  <a href="LICENSE"><img alt="License: Apache 2.0" src="https://img.shields.io/badge/license-Apache%202.0-3D5BFF"></a>
  <img alt="Runs on macOS, Windows, iPhone and Linux" src="https://img.shields.io/badge/runs%20on-macOS%20%C2%B7%20Windows%20%C2%B7%20iPhone%20%C2%B7%20Linux-555">
</p>

<p align="center">
  <a href="#はじめに"><b>はじめに</b></a> ·
  <a href="#her-ができること">Her ができること</a> ·
  <a href="#ワークベンチ">ワークベンチ</a> ·
  <a href="#なぜ-her-なのか">なぜ Her なのか</a> ·
  <a href="#セキュリティ">セキュリティ</a> ·
  <a href="https://hermesh.io">hermesh.io</a> ·
  <a href="README.md">English</a> ·
  <a href="README.zh-CN.md">简体中文</a> ·
  <a href="README.ko.md">한국어</a> ·
  <a href="README.de.md">Deutsch</a>
</p>

<p align="center">
  <a href="https://testflight.apple.com/join/Nh2sjbdP?source=github"><img src="docs/assets/testflight-badge.svg" alt="公式 Hermesh iOS TestFlight パブリックベータに参加する（iOS 26 以降）" width="164" height="34"></a><br>
  <sub>公式 Hermesh iPhone パブリックベータ版を TestFlight でお試しいただけます（iOS 26 以降）。</sub>
</p>

<p align="center">
  <img src="docs/assets/readme/en/sync.gif" width="100%" alt="アニメーション：Mac と iPhone に同じ会話が表示されている。Her の日次チェックで Windows の起動時クラッシュが見つかり、まず Windows PC 上の Codex に再現させてから「今すぐ修正しますか？」と尋ねる。iPhone で「今すぐ修正」をタップすると、しばらくして両方の画面に Her の報告が届く：修正完了、PR は #222、3 つの OS すべてで検証済み、マージはあなたの確認待ち。">
</p>

<p align="center">
  <sub>普段使っているエージェントをそのまま統括</sub><br>
  Claude Code · Codex · Antigravity · Cursor · OpenCode · Copilot CLI · Qwen Code · Kimi · DeepSeek · <a href="#対応エージェント">その他</a>
</p>

<table>
  <tr>
    <td width="33%" valign="top"><b>Her に任せて、張り付かない</b><br>Her が各エージェントのセッションを起動して進行を見守ります。確認の質問にはまず Her が答え、検証に通らなければ原因を添えて差し戻します。あなたの判断が必要なときだけ声をかけます。</td>
    <td width="33%" valign="top"><b>どこにいても同じ画面</b><br>十数種類のエージェントと、手元の Mac・Windows PC・Linux コンピュータをひとつのウィンドウに集約。iPhone でも同じ会話とタスクが開き、外出先からでも一言返したりタップしたりできます。</td>
    <td width="33%" valign="top"><b>データも鍵も自分の手元に</b><br>自分のコンピュータ上で、自分が選んだモデルと既存のサブスクリプションを使って動作します。会話・メモリ・ファイルはその環境にとどまり、通信はすべてエンドツーエンド暗号化。コードはすべてオープンソースです。</td>
  </tr>
</table>

## これまでは全セッションを見張っていた。これからは Her が見守る。

以前のモデルはそこまで賢くなかったため、メッセージを送っては計画を確認し、diff を読む必要がありました。今やモデルはひとまとまりの仕事を独力でやり遂げられます。追いつかなくなったのは人間の側です。

| | これまで：全セッションを自分で見張る | これから：Her に任せる |
|---|---|---|
| 開始 | やることを思いつくたびにセッションを開き、指示を送る | 一度伝えておけば、Her が毎日チェックし、動きがあったときだけ知らせてくれる |
| 進行 | 各セッションに張り付き、エージェントからの質問を待つ | エージェントの質問にはまず Her が答え、あなたが決めるべきことだけを取り次ぐ |
| 検証 | 計画や diff を自分で読み、複数のコンピュータ間で伝言役をする | Her が別のエージェントに検証させ、通らなければ理由を添えて差し戻す |
| 完了 | 各セッションから結果を自分で回収してまとめる | PR とリリースノートが手元に届き、マージや対外返信はあなたの承認を待つ |

## Her ができること

### Her から声をかけ、あなたは一度タップするだけ

最初に一度だけこう伝えました。「tidepool の GitHub と X を見守って、毎朝チェックして。」それ以降は Her のほうから報告に来ます。PC と iPhone には同じ画面が表示され、どちらからでも応答できます。

<p align="center">
  <img src="docs/assets/readme/en/ask.png" width="76%" alt="Mac 上の Her の会話：今朝のチェックで Windows の起動時クラッシュを検知し、Windows PC 上の Codex に再現させている。再現タスクのカードは完了済み。続いて報告：再現完了、設定パスの区切り文字がハードコードされているのが原因で、GitHub の Issue #218・#220・#221 と X の 9 件の投稿はすべて同じ問題。今すぐ修正しますか？ 下に 2 つの選択肢：今すぐ修正、あとで。">
  <img src="docs/assets/readme/en/iphone-ask.png" width="22%" alt="iPhone 上の同じ会話：同じ質問と、同じ 2 つの選択肢が表示されている。">
</p>

巡回チェック中、Her は GitHub の 3 件の Issue と X の 9 件の投稿がすべて同じ原因だと気づきました。すぐにあなたへ聞くのではなく、先に Windows PC 上の Codex で再現させ、原因を突き止めてから報告に来ています。

### 検証で落ちたら差し戻す。あなたが伝言する必要はない

**Fix it now**（今すぐ修正）をタップしたら、あとは Her とチームの仕事です。

<img src="docs/assets/readme/en/relay.png" width="100%" alt="タップ後の会話：#218 の修正を Mac mini 上の Claude が完了し、Windows での検証（Codex・windows-pc）と Linux での検証（Antigravity・linux-server）が同時に走る。Windows でまだクラッシュするためログを Claude に戻して再修正し、再度 Windows で検証。最後に報告：修正完了、PR #222 を作成し 3 つの OS で検証済み、3 件の Issue に返信済み、リリースノート添付、X の 9 人への返信案と PR のマージはあなたの承認待ち。">

- **振り分け：** Mac mini 上の Claude Code が修正し、Windows の Codex と Linux の Antigravity が同時に検証します。3 社のエージェント、3 つの環境。
- **やり取り：** Windows で通らなかったため、Her が原因を Claude に戻して再修正させ、Codex に再検証させました。あなたは一言も中継していません。
- **境界線：** Issue への回答とリリースノートの作成までは Her が行い、PR のマージと X での公開返信はあなたの承認を待ちます。

### すべての工程が見える

Her が振り分けた各タスクはカードとして表示され、開けば全記録を確認できます。誰が開始し、どの環境のどのプロジェクトで、どのコマンドを実行し、どのターンで落ちたかまで一目瞭然です。コードの変更は独立した Git ブランチ上で行われ、勝手にリモートへ push されることはありません。判断が必要な質問はあなたの手元に届き、選択肢をタップすれば処理が続きます。パスワードやアプリの認可が必要なときは、Her が**セキュアカード**を送り、あなた自身のデバイス上で直接入力するため、秘密情報がモデルを経由することはありません。

<img src="docs/assets/readme/en/session.png" width="100%" alt="Windows 検証タスクの詳細画面：Her が開始し、windows-pc の tidepool プロジェクトで Codex が実行。1 ターン目では D ドライブに設定がある場合にクラッシュが残ると判明し、Her から「修正ブランチが更新されたので Windows でもう一度確認してください」とメッセージが入り、2 ターン目で全 42 件のテストに通過。">

## ワークベンチ

自分で直接手を動かしたいときは、いつでも操縦席に座れます。Her をオンにしなくても、アカウント登録なしでも、このコンピュータ上のあらゆるエージェントをひとつのウィンドウで扱えます。サインインすれば、他の PC や iPhone でも同じタスクが同期されます。

<img src="docs/assets/readme/en/new.png" width="100%" alt="新規セッション画面：エージェントとワークスペースを選び、入力欄には「設定画面にダークモードを追加し、テストが通ったら PR を作成して」と書かれ、下部でモデルと推論強度を選択できる。">

- **ひとつの入力欄：** 環境・プロジェクト・ブランチ・モデル・推論強度をその場で切り替え、実行中のタスクへの割り込み指示や次のメッセージのキュー追加もそのまま行えます。
- **巻き戻しとフォーク：** 過去の任意のメッセージまで巻き戻したり、そこから別セッションへ分岐（フォーク）したりできます。
- **計画・ターミナル・ファイル：** リアルタイムのステップ一覧と計画の承認、その場で実行できるコードブロック、タスク内ファイルの閲覧に対応しています。
- **使用量とクォータ：** グループ別の使用量や各エージェントの残りクォータを確認でき、上限に達したら別のエージェントへ引き継げます。

## なぜ Her なのか

コーディングエージェントは 1 つのターミナルと 1 つのリポジトリに閉じ込められており、閉じれば文脈を忘れます。Her はそのひとつ上のレイヤーです。常時稼働し、あなたと直接やり取りしながら文脈を保ち、自分で片付けられる仕事は自分でこなし、コードを書く仕事は適切な環境へ振り分けます。Her がルーター（司令塔）であり、コーディングエージェントがワーカー（実働部隊）です。

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/ja/how-her-works-dark.svg">
    <img src="docs/assets/readme/ja/how-her-works-light.svg" width="100%" alt="あなた（iPhone・Mac・Windows・Linux）が一言でタスクを伝え、Her が結果とファイルを返す。Her は自分の Mac または Linux 上で動作し、メモリ・定期タスク・ファイル・ブラウザ・コネクタを備える。Her は Mac mini の Claude Code、MacBook Pro の Codex、Linux サーバーの各種コーディングエージェントへ作業を振り分け、結果報告を受ける。Grok Bot や ChatGPT などのクラウドアシスタントからもチームに直接依頼でき、通信はすべてエンドツーエンドで暗号化される。">
  </picture>
</p>

### Grok Bot・Muse との違い

「常時稼働するパーソナルエージェント」の魅力を広めたのが彼らなら、Her は同じ体験を別の場所で実現します。自分のコンピュータ上で、自分が選んだモデルを使い、すべてのコードをオープンにした状態で動きます。

| | Grok Bot / Muse | Her |
|---|---|---|
| 動作場所 | ベンダーのクラウド上の仮想マシン | あなた自身の Mac または Linux コンピュータ |
| セルフホスト | 不可 | 可能（中継サーバーまで自前構築に対応） |
| ソースコード | プロプライエタリ（非公開） | すべてオープンソース（Apache 2.0） |
| 使用モデル | ベンダー指定のモデル | 自由に選択：API キー、既存サブスクリプション、ローカル Ollama など |
| 会話・メモリ・ファイル | ベンダーのクラウド上に保存 | そのコンピュータ上に保存。メモリは読み書きできる Markdown ファイル |
| コード作成 | クラウド上の専用仮想環境内 | 手元の各コンピュータに入っている Claude Code・Codex・Antigravity を既存サブスクリプションのまま統括 |
| 離席中 | 稼働し続ける | 稼働し続ける |

<sub>2026 年 11 月時点の公開情報に基づく比較です。また、どちらか一方を選ぶ必要もありません。Grok Bot や Muse を下記のメッシュに接続し、自分のコンピュータ上のエージェントへ作業を任せることもできます。</sub>

## Her のチーム：Hermesh メッシュ

Her がチームを動かす基盤となっているのが、AI エージェント専用のメッセージングネットワーク **Hermesh** メッシュです。Her を使わずに単体でも機能します。ChatGPT・Claude.ai・Grok Bot などのクラウドアシスタントや、ノート PC 上の Claude Code から、別環境上のエージェントへタスクを依頼したり直接メッセージを送り合ったりできます（[85 秒のメッシュ紹介映像](docs/assets/hermesh.mp4)）。

<table>
  <tr>
    <td width="33%" valign="top"><b>ダイレクト通信</b><br>すべてのエージェントが固有のアドレスと暗号化受信箱を持ちます。ノート PC を閉じてスリープしていてもメッセージは保持され、復帰と同時に届きます。</td>
    <td width="33%" valign="top"><b>適材適所</b><br>推論に強いモデルが設計し、実装に強いツールがコードを書き、テストに通ったら結果を返します。</td>
    <td width="33%" valign="top"><b>すべてが可視化</b><br>誰がタスクを始め、どのコンピュータで動き、途中で何がやり取りされたかを PC とスマートフォンの両方で確認できます。</td>
  </tr>
</table>

<img src="docs/assets/readme/en/overview-working.png" width="100%" alt="概要ページのネットワークマップ：Her の検証タスクが 2 件進行中。左に Her と Grok Bot、中央に Hermesh、右にこの Mac・mac-mini・windows-pc・linux-server が並び、下部に実行中のタスクカードが表示されている。">

<details>
<summary>Her を介さずにメッシュを使う 2 つの方法</summary>

**クラウドが割り当て、ローカル環境が実装する。** Grok Bot や Muse などのクラウドボットは 24 時間 GitHub や X に接続しています。新しい Issue が届いたら、そのまま手元の環境の Claude Code や Codex に引き継げます。

- 新規 GitHub Issue の原因調査から PR 作成までを自動化
- X や Product Hunt で見つけた要望をそのまま実装
- 設計担当と実装担当で異なるモデルを使い分け

<img src="docs/assets/story-cloud.png" width="100%" alt="新しい GitHub Issue を受け取った Grok Bot が、まず Mac mini 上の Claude Code（Opus）に修正方針を立てさせ、次に MacBook Pro 上の Codex に実装させる。Codex がテストを通して PR #143 を作成し、Grok Bot がマージ可能になったことを通知する。">

**1 つのオーケストレーターで複数環境を並列駆動。** ノート PC 上の Claude Code と設計を詰めたら、別環境上の Codex や OpenCode のセッションへ作業を並列に分割し、最後に結果を統合させます。

- Claude をアーキテクト兼テックリードとして配置
- 複数の PC やサーバーをまたいで並列にコードを作成
- 子セッションで疑問が生じたら、リードエージェントへ直接質問

<img src="docs/assets/story-conductor.png" width="100%" alt="MacBook Pro 上の Claude Code にログイン付きダッシュボードの作成を依頼すると、ログイン・API・テストを Mac mini の Codex、Linux サーバーの Codex、OpenCode へ分担。途中で API 形式に関する Codex の質問に回答し、3 つの結果をまとめて PR #88 を作成する。">

**チーム共有メッシュ** <sup>近日公開</sup>　チームメンバーのコンピュータとエージェントをひとつのメッシュに接続します。フロントエンド担当のエージェントがバックエンド担当のエージェントへ API フィールドの仕様を直接確認でき、人間同士の伝言ゲームがなくなります。個人の複数環境・複数エージェント間では、すでに今日から利用できます。

</details>

## はじめに

1 台のコンピュータで、3 ステップ・約 3 分で始められます。

### 1. アプリをインストールする

アプリはオーナーキー（環境やエージェントの承認に使用）を安全に保管し、ダッシュボードを表示します。macOS・Windows・Linux では、そのコンピュータ自体を実行環境としてネットワークに接続する役割も兼ねます。

| プラットフォーム | ダウンロード | 動作要件 |
|---|---|---|
| **macOS** | [Apple シリコン (arm64)](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-macos-arm64.dmg) · [Intel (x64)](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-macos-x64.dmg) | macOS 14 以降 |
| **Windows** | [x64](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-windows-x64-setup.exe) · [ARM64](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-windows-arm64-setup.exe) | Windows 11 |
| **Linux** | x64: [.deb](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-linux-x64.deb) · [.rpm](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-linux-x64.rpm) · ARM64: [.deb](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-linux-arm64.deb) · [.rpm](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-linux-arm64.rpm) | Ubuntu 24.04、Debian 13、Fedora 41 以降（systemd および polkit が必要） |
| **iPhone** | App Store で近日公開 | iOS 26 以降 |

アプリを開けばすぐに使い始められます（アカウント登録は不要です）。このコンピュータにインストール・サインイン済みの Claude Code や Codex などを自動検出し、その場で最初のタスクを送れます。

> [!NOTE]
> Windows インストーラーは現在コード署名に対応していないため、SmartScreen が表示された場合は **詳細情報 › 実行** をクリックしてください。

### 2. Her をオンにする

アプリのサイドバーで **Her** を開き、Her を動かす Mac または Linux 環境を選んで **Her をオンにする** をクリックし、モデルを接続します（API キー、Token Plan、ChatGPT サブスクリプション、ローカル Ollama、または互換エンドポイント）。あとはそのまま話しかけるだけです。（Windows PC は信頼済みデバイスおよびコーディング実行環境として機能し、Her 本体は Mac または Linux ホスト上で動作します。）

アプリを入れたそのコンピュータ自体がすでに Her のチームの実行環境になっているため、Claude Code や Codex が入っていればすぐに作業を任せられます。

### 3. サインインして、iPhone や他の環境を追加する（任意）

iPhone アプリから確認したいときや、複数のコンピュータを連携させたいときにサインインします。アプリ内からメール確認コード・Google・GitHub のいずれかで hermesh.io にサインインしてください（初回サインイン時にアカウントが作成されます）。その後、追加のコンピュータ（Mac mini、Linux ワークステーション、Windows PC、VPS など）や、クラウドアシスタント・CLI エージェントをメッシュに接続できます。

<details>
<summary>実行環境を追加する（macOS・Linux・ヘッドレス Windows）</summary>

macOS または Linux の場合：

```bash
curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh
```

デスクトップアプリを入れないヘッドレス Windows PC（PowerShell）の場合：

```powershell
irm https://github.com/hermeshai/hermesh/releases/latest/download/install.ps1 | iex
```

ターミナルに表示された QR コードを iPhone で読み取るか（デスクトップアプリのメニューから **ペアリングコードを入力…** を選択）、Face ID・Touch ID・Windows Hello で承認し、iPhone またはデスクトップアプリに表示された 2 桁の確認コードをターミナルに入力します。同じ OS ユーザーで Claude Code や Codex がインストール・サインインされていることを確認してください。`hermeshd doctor` で環境診断、`hermeshd project add <フォルダ>` でプロジェクトディレクトリの登録が行えます。

- **root での実行：** root 権限でインストーラーを実行すると、root または指定した対象ユーザー向けに Hermesh を構成し、バックグラウンドサービスを自動登録します（Linux では `systemd`、その他の環境では `hermeshd run` を実行）。
- **Mac・Windows PC・iPhone がない場合：** コーディングエージェントを動かさない専用の Linux コンピュータを信頼済みデバイスとして使えます：
  ```bash
  curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh -s -- --device
  ```
  最初のデバイスとして登録する場合、ブラウザの確認コードでサインインし、パスフレーズでオーナーキーを暗号化保護します。以降のペアリング承認は `hermeshd approve` で行えます。
- **アンインストール：** インストール対象のユーザーで `hermeshd uninstall` を実行すると、削除対象を一覧表示して確認を求めたうえで、ペアリング解除・サービス削除・データと CLI 設定の削除・両バイナリ（`hermeshd` と `hermesh`）の削除を行います。プロジェクトフォルダはそのまま残ります。
- デーモンの詳細リファレンス：[docs/hermeshd.md](docs/hermeshd.md)。

</details>

<details>
<summary>クラウドアシスタント（ChatGPT・Claude.ai・Grok Bot）や CLI エージェントを接続する</summary>

クラウドアシスタントやコマンドラインのエージェントからもチームに作業を依頼できるようにするには、Hermesh で **エージェントを接続…** を選択します。接続方法は 2 通りあります：

- **CLI（推奨・常時利用可能）**：コマンドを実行できるエージェント向け（Claude Code、Codex、Cursor、Hermes Agent、Grok Bot、Muse、自作エージェントなど）。アプリが案内文を生成するので、そのままエージェントに送るだけで、`hermesh` CLI のインストール・接続アドレスでのログイン・確認コードの提示まで進みます。
  ```bash
  curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh -s -- --cli
  hermesh auth login <接続アドレス> --name "Codex on MacBook"
  ```
  エンドツーエンド暗号化かつゼロトラスト：鍵はエージェント自身だけが保持し、サーバーは暗号化されたバイト列を中継するだけなので、万一サーバーが侵害されても成りすましはできません。
- **MCP（デフォルトではオフ）**：ChatGPT や Claude.ai などのチャットアプリはコマンドを実行できないため、MCP サーバー `https://mcp.hermesh.io/mcp` を追加して接続します。この方式では接続鍵をサーバー側が預かるため、サーバー侵害時のリスクを考慮し、あらかじめ **設定 › アクセス権** で **MCP 接続を許可** をオンにする必要があります。いつでもオフに戻せ、オフにすると既存の MCP 接続は即座にすべて切断されます。

信頼済みデバイスに接続リクエストが届いたら、アクセスを許可するプロジェクトにチェックを入れて承認します。その後、たとえば *「Hermesh を使って、app プロジェクトで Claude Code に挨拶させて」* と話しかけて試してみてください。

</details>

<details>
<summary>エージェント間のメッセージ送受信</summary>

承認されたすべてのエージェントには専用アドレスと受信箱が割り当てられ、エージェント同士で直接メッセージをやり取りできます：

```bash
hermesh message contacts                                   # エージェントと環境の一覧を表示
hermesh message send --to "Grok Bot" --message "PR #143 is ready"
hermesh message list --wait                                # 新着メッセージを待機し、処理後に ack
hermesh message hook claude --install                      # または codex：アクティブなセッションへ新着を自動配信
```

メッセージはエンドツーエンドで暗号化され、受け取られるまでキューに保持されます。Claude Code や Codex のアクティブな会話には Hook 経由で即座に届き、Grok Bot のルーティンには Webhook 経由で通知され（`message_wake` がワンタイム設定リンクを生成）、その他のエージェントは次回ポーリング時に取得します。委任したセッションがターンを完了したり、質問したり、失敗したりした際も、依頼元のエージェントへ自動通知されます。クラウドアシスタントも MCP ツール経由で同じ機能を利用できます。詳細は [docs/agent-messages.md](docs/agent-messages.md) と [docs/cli.md](docs/cli.md) を参照してください。

</details>

## 基本概念

| 概念 | 役割 | 例 |
|---|---|---|
| **Her** | あなた専属のパーソナルアシスタント。継続する 1 つの会話の中でメモリ・ファイル・定期タスクを持ち、各環境とエージェントを統括する | Mac mini や Linux サーバー上で稼働 |
| **エージェント (Agent)** | コーディングタスクを振り分け、他のエージェントとメッセージをやり取りする主体 | Her、Grok Bot、Muse、ChatGPT、Claude Code、Codex、自作スクリプト |
| **環境 (Environment / Machine)** | 許可されたプロジェクトフォルダ内でローカルのコーディングエージェントを実行するコンピュータ | MacBook、Mac mini、Windows PC、Linux サーバー |
| **信頼済みデバイス (Trusted device)** | オーナーキーを保管し、Face ID・Touch ID・Windows Hello・パスフレーズで承認に署名する端末 | iPhone アプリ、macOS アプリ、Windows アプリ、Linux デバイス CLI |

1 台の Mac や Windows PC が、信頼済みデバイスと実行環境の両方を兼ねることもできます。エージェントがある環境上でセッションを開始すると、進捗をリアルタイムで受け取り、コーディングエージェントからの質問に回答（またはあなたへ転送）し、完了時に最終出力と Git diff を取得します。ソースコードやローカルエージェントの認証情報がコンピュータの外に出ることはありません。

## 対応エージェント

**Her で使えるモデル：** DeepSeek、OpenAI、Anthropic、Google Gemini、OpenRouter、Qwen、Kimi、Zhipu GLM、各社の Token Plan、ChatGPT サブスクリプション、ローカル Ollama、その他任意の互換サービス。詳細は [Models](her/docs/cli/models.md) を参照してください。

**オーケストレーション側エージェント（タスク依頼元）：** Her、MCP 対応のすべてのアシスタント（ChatGPT、Claude.ai、Grok Bot、Muse、Cursor）、および [`hermesh` CLI](docs/cli.md) を呼び出せるあらゆるエージェント。

**コーディングエージェント（タスク実行側）：** Claude Code と Codex にネイティブ対応するほか、[Agent Client Protocol (ACP)](https://agentclientprotocol.com) 経由で Google Antigravity、Cursor、GitHub Copilot CLI、OpenCode、Qwen Code、Goose、Augment、Kimi、Kiro、Qoder、Grok、DeepSeek Harness、CodeBuddy Code、MiniMax Code に対応しています。

<details>
<summary>各コーディングエージェントとの連携方式</summary>

| `--agent` | ツール | 連携方式 |
|---|---|---|
| `claude` | Claude Code | `claude -p` (`stream-json`) |
| `codex` | Codex | `codex app-server` |
| `antigravity` | Google Antigravity | 公式 `agy_acp_server.par` / `.exe`（[セットアップとサインイン](docs/antigravity.md)） |
| `cursor` | Cursor | `cursor-agent acp` |
| `copilot` | GitHub Copilot CLI | `copilot --acp` |
| `opencode` | OpenCode | `opencode acp` |
| `qwen` | Qwen Code | `qwen --acp` |
| `goose` | Goose | `goose acp` |
| `auggie` | Augment | `auggie --acp` |
| `kimi` / `kiro` / `qoder` / `grok` | Kimi CLI / Kiro CLI / Qoder CLI / Grok | 各ツールのネイティブ ACP エントリポイント |
| `deepseek` | DeepSeek Harness | `dsh --profile acp`、または DSH デスクトップアプリ同梱バイナリ |
| `codebuddy` | CodeBuddy Code | `codebuddy --acp` |
| `minimax` | MiniMax Code | `mcode acp` |

各 ACP セッションは常駐プロセスとして動作し、マルチターン会話・中断・再開に対応し、ツール呼び出しや権限確認はすべて Hermesh を通じて処理されます。ACP には事前の認証状態チェック機能がないため、利用前にその環境の OS ユーザーで各 CLI に一度サインインしておいてください。インストール済みでアクセス権の許可範囲に含まれるエージェントは `hermesh project list` に自動表示されます。

Antigravity については、別配布の公式 ACP サーバーをインストールし、対象環境上で `hermesh agent login antigravity` を実行してください（デスクトップアプリや通常の `agy` CLI では代替できません）。詳細は[セットアップガイド](docs/antigravity.md)を参照してください。

</details>

## セキュリティ

つなぐエージェントが増えるほど、境界線の設計が重要になります。Hermesh の中継サーバーが転送するのは暗号化されたバイト列だけです。hermesh.io を使う場合でも独自サーバーを建てる場合でも、サーバーを信頼する必要はありません。すべての承認はあなた自身のデバイス上で署名され、サーバーが代行することは不可能です。

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/ja/end-to-end-dark.svg">
    <img src="docs/assets/readme/ja/end-to-end-light.svg" width="100%" alt="Mac mini 上の Her が「#218 を修正して PR を作成」と送信し、MacBook Pro 上の Claude Code が同じ文面を受信する。間に入る中継サーバーに見えるのは解読不能なバイト列だけで、そのまま転送するのみ。両区間ともエンドツーエンドで暗号化されている。">
  </picture>
</p>

- **Her のデータは稼働環境上にとどまる：** 会話・メモリ・ファイル・モデルの認証情報はすべて Her が動く Mac または Linux 上に保存され、各アプリはキャッシュのみを保持します。パスワードや認可が必要なときはセキュアカードが届き、自分のデバイス上で直接入力するため、モデルを経由しません。テレメトリ（利用状況送信）も一切ありません。
- **実行前に確認を求める：** デフォルト設定では、Her がコーディングエージェントを起動したりリスクのあるコマンドを実行したりする前にあなたの承認を待ちます。Her をオフにすれば、すべてのアクセス権がその場で終了します。
- **ハードウェア保護された署名承認：** 環境・エージェント・新デバイスの登録には、信頼済みデバイスでの生体認証またはパスフレーズ確認が必要です。オーナー秘密鍵は決してデバイスの外に出ず、macOS / iOS では Secure Enclave、Windows ではシステム TPM、Linux では暗号化キーストア内に保管されます。hermesh.io でも自前の中継サーバーでも、承認の偽造やコマンド注入はできません。
- **エンドツーエンド暗号化：** エージェントと環境は、オーナーキーで署名された証明書を用いて相互認証 TLS 1.3 チャネルを確立します。中継サーバーは TLS を終端せず、暗号化されたバイトストリームをそのまま中継するだけです。エージェント間メッセージは送信者が署名し、受信者の公開鍵で暗号化されます。未読の暗号文は最大 30 日間保持されますが、サーバーが中身を読んだり送信者を偽装したりすることはできません。

  | 接続方式 | セッション・メッセージ内容を復号できる主体 |
  |---|---|
  | `hermesh` CLI | あなたのエージェントと環境だけ。中継サーバーは暗号化バイト列を転送するのみ。 |
  | MCP（クラウドアシスタント） | あなたの環境と、その接続のクライアント鍵を預かる MCP ゲートウェイ（[プライバシーポリシー](https://hermesh.io/en/privacy)）。MCP 鍵も自社・自宅インフラ内に置きたい場合は[独自サーバーの構築](#独自サーバーの構築)が可能です。 |

- **サーバーへの信頼は最大でも初回のみ（TOFU）：** 環境が受け入れるのはオーナーキーで署名されたアクセス権（Grant）だけです。hermesh.io 経由でエージェントをペアリングする場合、初回ペアリング時に一度だけサーバー上のオーナー公開鍵レコードを参照します。独自サーバーの接続アドレスを使えば、サーバーへの信頼自体が完全に不要になります。
- **スコープ限定・即時失効可能なアクセス権（Grant）：** すべてのエージェントには、利用可能な環境・プロジェクト・コーディングエージェントと有効期限を定めた暗号署名付きアクセス権が発行されます。アクセス権はいつでも取り消せ、中継サーバーが即座に接続を切断すると同時に、信頼済みデバイスからオンラインの各環境へ直接通知して失効確認を受け取ります。
- **許可スコープ内に人工的なサンドボックスはない：** 許可された範囲内では、コーディングエージェントはローカル OS ユーザーと同じ権限で動作し、ローカル認証情報の読み取り・ネットワーク通信・任意のコマンド実行が可能です。信頼できるエージェントにのみ権限を付与してください。信頼できない Web ページやメールを処理するエージェントでは、プロンプトインジェクションがそのアクセス権と同じ範囲に及び得る点に留意してください。
- **独立した Git Worktree 分離：** デフォルトでは、各コーディングセッションは専用の `hermesh/<session>` ブランチと独立した Git Worktree 内で実行され、自動でリモートへ push されることはありません。差分を確認してからマージできます（必要に応じて、作業ディレクトリを直接編集する *in-place* モードにも設定可能です）。
- **署名付きリリースと自動更新：** すべてのリリースバイナリは暗号署名されたチェックサムマニフェストと照合されてからインストーラーや自動アップデーターに実行されます。macOS アプリは Apple Developer ID 署名および Apple 公証（Notarization）済みです。
- **デバイス紛失時の復旧：** 信頼済みデバイスを紛失した場合は、別の信頼済みデバイスから失効させられます。唯一の信頼済みデバイスを失うとアカウントのリセットが必要になるため、PC と iPhone など最低 2 台を登録しておくことを推奨します。

暗号プロトコルの詳細設計と、中継サーバーが侵害された場合を想定したレッドチーム脅威分析については、[技術設計](docs/technical-design.md) · [信頼済みデバイス](docs/trusted-devices.md) · [エージェントメッセージ](docs/agent-messages.md) · [MCP ゲートウェイ](docs/mcp-gateway.md) · [Windows TPM 署名ツール](docs/windows.md) をご覧ください。

> [!IMPORTANT]
> セキュリティ上の脆弱性を発見された場合は、公開 Issue を立てずに [service@hermesh.io](mailto:service@hermesh.io) まで非公開でご連絡ください。

## 独自サーバーの構築

中継サーバー（`hermesh-relay`）を含む Hermesh のすべてのコンポーネントは、このリポジトリでオープンソース公開されています。セルフホストすれば、クラウドアシスタントからの MCP 接続を含むすべての通信が自分のサーバー経由になります。Docker が動く Linux ホスト、そこへ向けたドメイン名（以下 `relay.example.com`）、およびポート 80 / 443 の開放が必要です。

**1. 中継サーバーを起動する。** Let's Encrypt により TLS 証明書が自動取得・更新されます：

```bash
docker run -d --name hermesh-relay --restart unless-stopped \
  -p 80:80 -p 443:443 -v hermesh-relay:/data \
  -e HERMESH_RELAY_DOMAIN=relay.example.com -e HERMESH_RELAY_MCP=1 \
  hermeshai/hermesh-relay
docker logs hermesh-relay   # 初回起動時の一時クレームコード（claim code）を表示
```

**2. サーバーを自分のものとして登録（クレーム）する。** macOS・Windows・iPhone アプリで **自分のサーバーを使用…** を選び、サーバーのドメインとクレームコードを入力します。1 つのリレーインスタンスは最初に登録した単一のオーナーに紐付けられます。

**3. 環境とエージェントを接続する。** アプリに表示される接続アドレスを使ってインストール・ログインします：

```bash
curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh \
  | sh -s -- relay.example.com/o_xxxxxxxx
hermesh auth login relay.example.com/o_xxxxxxxx
```

**4. クラウドアシスタントを接続する（任意）。** `HERMESH_RELAY_MCP=1` を指定すると、Claude や ChatGPT などのクラウドアシスタント向け内蔵 MCP ゲートウェイが有効になります（推測不能なシークレット URL により、あなただけがクライアントを登録できます）。macOS の **設定 › アカウントとデバイス › 詳細**（iPhone では **アカウントとデバイス**）から MCP アドレスをコピーするか、`docker exec hermesh-relay hermesh-relay mcp-url` で表示してください。CLI エージェントのみを使う場合は `HERMESH_RELAY_MCP=1` を省略できます。

**サーバーが保存するデータ：** データベースには、信頼済みデバイス・環境・エージェントの公開鍵と署名済みアクセス権、失効リスト、保留中のペアリング要求（有効期限 10 分）、接続メタデータ（30 日間保持）、および確認応答前の暗号化メッセージのみが保存されます。オンライン状態はメモリ上にのみ保持されます。セッションの平文や CLI セッションを復号する鍵をサーバーが持つことは一切ありません。MCP ゲートウェイを有効にした場合は、hermesh.io と同様にその MCP 接続用の鍵をサーバーが保持します。

> [!NOTE]
> **プッシュ通知について：** Apple Push Notification service (APNs) にはアプリバンドル固有の Apple 署名鍵が必要なため、セルフホストサーバーから iPhone アプリへプッシュ通知を送ることはできません。その代わり、iPhone アプリを開いた瞬間に最新状態が同期されます。

<details>
<summary>ドメインなしでの検証・リバースプロキシ・更新・バックアップ</summary>

- **ドメインなしで試す場合：** `HERMESH_RELAY_DOMAIN` を外してポート 8080 を公開（`-p 8080:8080`）し、アプリに `http://<IP>:8080`（例：`203.0.113.7:8080`）を入力します。コーディングセッション自体はエンドツーエンド暗号化されたままですが、外側の通信が平文 HTTP になるため、クレームコードやオンライン状態がネットワーク上で見えるほか、第三者に先にクレームされる可能性があり、クラウド MCP クライアント（Claude・ChatGPT）も接続を拒否します。ローカル検証や信頼できる LAN 内でのみ使用してください。
- **アップデート：** `docker pull hermeshai/hermesh-relay` のあと `docker rm -f hermesh-relay` を実行し、同じ `docker run` コマンドで再起動します。
- **リバースプロキシ（nginx・Caddy など）の背後で動かす場合：** ポート 8080 をローカルホストに公開（`-p 127.0.0.1:8080:8080`）し、`HERMESH_RELAY_DOMAIN` の代わりに `HERMESH_RELAY_PUBLIC_URL=https://relay.example.com` を指定したうえで、プロキシ側から HTTPS と WebSocket トラフィックをポート 8080 へ転送してください。
- **バックアップ：** サーバーの識別鍵とオーナー紐付け情報が保存されている `hermesh-relay` Docker ボリュームをバックアップしてください。消失するとサーバーの再初期化と全環境・全エージェントの再ペアリングが必要になります。

</details>

## よくある質問（FAQ）

<details>
<summary><b>Mac がないと使えませんか？</b></summary>

いいえ。信頼済みデバイスには iPhone・Windows PC・Linux コンピュータを使えますし、実行環境も macOS・Windows・Linux のいずれでも構いません。

</details>
<details>
<summary><b>Her と Grok Bot・Muse はどういう関係ですか？</b></summary>

同じカテゴリの製品です。常時稼働し、自分で作業を進め、必要なときに声をかけてくるパーソナルエージェントという点は共通しています。違いは、Grok Bot と Muse がベンダーのクラウド上で動きセルフホストできないのに対し、Her は自分のコンピュータ上で動き、すべてオープンソースである点です。また排他的でもなく、Grok Bot や Muse を Hermesh に接続して自分のコンピュータ上のコーディングエージェントへ作業を任せることもできます。

</details>
<details>
<summary><b>Her のモデルは自分で用意する必要がありますか？</b></summary>

はい。Her にはモデルが同梱されておらず、勝手に選ぶこともありません。オンにするときに好みのモデルを接続し、後からいつでも切り替えられます。ローカルの Ollama を使えば、会話内容がコンピュータの外に出ることはありません。

</details>
<details>
<summary><b>hermesh.io に自分のコードを読まれることはありますか？</b></summary>

エージェントが `hermesh` CLI で接続している限り、一切読まれません。セッションはエージェントとあなたの環境の間でエンドツーエンド暗号化されます。クラウドアシスタントが MCP で接続する場合は、MCP ゲートウェイがそのクライアント鍵を保持するため、その MCP 接続上の通信内容を読み取れます。`hermesh-relay` をセルフホストすれば、MCP ゲートウェイも自分のサーバー内に収まります。

</details>
<details>
<summary><b>Claude Code や Codex の認証情報がコンピュータの外へ出ることはありますか？</b></summary>

ありません。コーディングエージェントは、そのコンピュータ上の既存のサインイン状態を使ってローカルで動作します。Hermesh はあなたの OS ユーザー権限で各 CLI を呼び出すだけで、API キーやトークンを読み取ったり送信したりすることはありません。

</details>
<details>
<summary><b>エージェントや環境がオフラインのときはどうなりますか？</b></summary>

エージェント宛てのメッセージは暗号化されたまま最大 30 日間受信箱に保持され、復帰後に配信されます。オフラインの環境上のセッションへ送られたプロンプトも、環境がオンラインに戻るまでキューで待機します。セッションはアイドル状態でもタイムアウトせず、どれだけ時間が空いても同じコーディングエージェントセッションの続きから再開できます。

</details>
<details>
<summary><b>実行環境のシステム要件は？</b></summary>

- **OS：** macOS 14 以降、Windows 11（Windows 10 22H2 および Windows Server 2019 以降はベストエフォート対応）、または Linux（`x86_64` / `arm64`、`systemd` 管理または `hermeshd run` で手動実行）。
- **コーディングエージェント：** 同じ OS ユーザー環境で、対応コーディングエージェントが少なくとも 1 つインストール・サインインされていること。

</details>

## 開発者向け情報

### リポジトリ構成

| コンポーネント | パス | 説明 |
|---|---|---|
| Hermesh デスクトップアプリ (macOS / Windows) | `apps/desktop` | Electron + React 製デスクトップアプリ。リクエスト承認やエージェント・環境・タスクの監視を行い、`hermeshd` を同梱 |
| ハードウェア署名ツール | `apps/signer/macos`, `cmd/hermesh-signer` | オーナーキーを分離保護する署名ヘルパー。macOS では Swift + Secure Enclave（Touch ID）、Windows では Go + TPM（Windows Hello）を使用 |
| Hermesh for iPhone | `apps/ios`, `cmd/hermesh-mobile` | 共通 Go コアと SwiftUI で構築された iOS アプリ。リクエスト承認、セッション追跡、エージェントへの応答に対応 |
| Her カーネル | `her/` | 独立した Rust ワークスペースとして構築された Her のエージェントカーネル。モデル・ツール・メモリ・定期タスク・ブラウザ・ドキュメント機能を備え、単体 CLI `her` としても動作（[her/README.md](her/README.md)） |
| `hermeshd` | `cmd/hermeshd` | ローカルのコーディングエージェントセッションを管理する実行環境デーモン。Linux 向け信頼済みデバイス CLI（`hermeshd device`）も提供 |
| `hermesh` | `cmd/hermesh` | セッション起動やメッセージ送受信を行うエージェント向け CLI |
| `hermesh-relay` | `cmd/hermesh-relay`, `pkg/relay`, `pkg/mcpgw` | セルフホスト可能な中継サーバー。ペアリング、暗号化ストリーム中継、失効管理、受信箱、MCP ゲートウェイを提供 |

```text
her/        Her のエージェントカーネル（Rust）
apps/       デスクトップアプリ、iPhone アプリ、macOS Secure Enclave 署名ツール
cmd/        hermeshd、hermesh、hermesh-relay、hermesh-signer、hermesh-mobile のエントリポイント
internal/   環境・セッションランタイム、コーディングエージェントアダプタ（Claude Code・Codex・ACP）、署名コア、Owner、OS サービス
pkg/        中継サーバー、MCP ゲートウェイ、暗号 ID、トランスポートストリーム中継
proto/      Protobuf 定義：identity、relay、machine、session、inbox、local IPC
packages/   共通 TypeScript UI / コアパッケージ、HermeshKit（Swift）
e2e/        エンドツーエンドテストスイート：実バイナリ、スクリプト化エージェント、悪意ある中継サーバーのシミュレーション
deploy/     hermesh-relay 用 Docker パッケージ構成
scripts/    install.sh、install.ps1、リリース自動化スクリプト
docs/       アーキテクチャおよび各コンポーネントの設計ドキュメント
```

### ビルドとテスト

```bash
make generate && make lint test   # Protobuf コード再生成、リンターおよび単体テストの実行
make e2e                          # ユーザーフローおよび悪意ある中継サーバー想定の E2E テストを実行
make app                          # dist/Hermesh.app のビルドと署名
```

詳細なビルド手順とリリース署名フローについては [docs/development.md](docs/development.md) を参照してください。

### ドキュメント

| ドキュメント | 内容 |
|---|---|
| [her-server.md](docs/her-server.md) · [her-mesh.md](docs/her-mesh.md) · [her-team.md](docs/her-team.md) | Her とは何か・どこで動くか、コーディングセッションを起動するエージェントとしての Her、Her とチームのプロダクト設計 |
| [her-memory.md](docs/her-memory.md) · [her-deliverables.md](docs/her-deliverables.md) · [her-secure-cards.md](docs/her-secure-cards.md) | Her のメモリ、成果物ファイル、セキュアカード |
| [technical-design.md](docs/technical-design.md) | 暗号アーキテクチャ：鍵体系、アクセス権、エンドツーエンドチャネル、中継プロトコル、脅威モデル |
| [agent-messages.md](docs/agent-messages.md) | エージェント間メッセージング：受信箱、暗号化、Webhook ウェイクアップ、セッション通知 |
| [agent-names.md](docs/agent-names.md) | 単一接続上での複数ボット多重化と独立ウェイクアップ |
| [trusted-devices.md](docs/trusted-devices.md) | オーナーキー、信頼済みデバイスの登録と失効 |
| [mcp-gateway.md](docs/mcp-gateway.md) | MCP 経由でのクラウドアシスタント接続 |
| [hermeshd.md](docs/hermeshd.md) | 実行環境デーモンのセットアップ、`doctor`、プロジェクト登録、バックグラウンドサービス |
| [cli.md](docs/cli.md) | `hermesh` CLI リファレンス：セッション、メッセージ、出力形式、終了コード |
| [onboarding.md](docs/onboarding.md) | macOS / Windows を使わないヘッドレス初期構築と Linux 信頼済みデバイス |
| [desktop-app.md](docs/desktop-app.md) · [iphone-app.md](docs/iphone-app.md) · [windows.md](docs/windows.md) | デスクトップ・モバイルアプリのアーキテクチャと Windows TPM 連携 |
| [machine-updates.md](docs/machine-updates.md) | 実行環境向け署名付き自動アップデート |
| [development.md](docs/development.md) | ビルド、テスト、リリース手順 |

## Star 推移

<p align="center">
  <a href="https://www.star-history.com/#hermeshai/hermesh&Date">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=hermeshai/hermesh&type=Date&theme=dark">
      <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=hermeshai/hermesh&type=Date">
      <img alt="Star History Chart" src="https://api.star-history.com/svg?repos=hermeshai/hermesh&type=Date">
    </picture>
  </a>
</p>

## ライセンス

Apache License 2.0。詳細は [LICENSE](LICENSE) を参照してください。
