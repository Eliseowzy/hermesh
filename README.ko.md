<p align="center">
  <a href="https://hermesh.io">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
      <img src="docs/assets/logo-light.svg" alt="Hermesh" height="44">
    </picture>
  </a>
</p>

<h1 align="center">손끝에 닿는 지능,<br>먼저 찾아오는 결과.</h1>

<p align="center">
  <b>모델은 이미 충분히 똑똑합니다. 부족한 건 내 주의력뿐입니다.</b><br>
  <b>Hermesh</b>의 <b>Her</b>는 세션을 관리하고 프로젝트를 챙기며 작업을 끝까지 완수하고, 결정이 필요한 순간에만 찾아옵니다. 오픈소스이며 내 컴퓨터에서 직접 실행되고, 평소 쓰던 Claude Code, Codex 등 십여 종의 에이전트를 그대로 지휘합니다.
</p>

<p align="center">
  <a href="https://github.com/hermeshai/hermesh/releases/latest"><img alt="Latest release" src="https://img.shields.io/github/v/release/hermeshai/hermesh?include_prereleases&sort=semver&label=release&color=3D5BFF"></a>
  <a href="https://github.com/hermeshai/hermesh/stargazers"><img alt="GitHub stars" src="https://img.shields.io/github/stars/hermeshai/hermesh?label=stars&color=3D5BFF"></a>
  <a href="https://github.com/hermeshai/hermesh/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/hermeshai/hermesh/actions/workflows/ci.yml/badge.svg"></a>
  <a href="LICENSE"><img alt="License: Apache 2.0" src="https://img.shields.io/badge/license-Apache%202.0-3D5BFF"></a>
  <img alt="Runs on macOS, Windows, iPhone and Linux" src="https://img.shields.io/badge/runs%20on-macOS%20%C2%B7%20Windows%20%C2%B7%20iPhone%20%C2%B7%20Linux-555">
</p>

<p align="center">
  <a href="#시작하기"><b>시작하기</b></a> ·
  <a href="#her가-하는-일">Her가 하는 일</a> ·
  <a href="#워크벤치">워크벤치</a> ·
  <a href="#왜-her인가">왜 Her인가</a> ·
  <a href="#보안-아키텍처">보안 아키텍처</a> ·
  <a href="https://hermesh.io">hermesh.io</a> ·
  <a href="README.md">English</a> ·
  <a href="README.zh-CN.md">简体中文</a> ·
  <a href="README.ja.md">日本語</a> ·
  <a href="README.de.md">Deutsch</a>
</p>

<p align="center">
  <a href="https://testflight.apple.com/join/Nh2sjbdP?source=github"><img src="docs/assets/testflight-badge.svg" alt="공식 Hermesh iOS TestFlight 공개 베타 참여하기(iOS 26 이상)" width="164" height="34"></a><br>
  <sub>TestFlight에서 공식 Hermesh iPhone 공개 베타를 사용해 보세요(iOS 26 이상).</sub>
</p>

<p align="center">
  <img src="docs/assets/readme/en/sync.gif" width="100%" alt="애니메이션: Mac과 iPhone에 같은 대화가 열려 있습니다. Her가 일일 점검 중 Windows 실행 시 크래시 제보를 발견하고, 먼저 Windows PC의 Codex로 문제를 재현한 뒤 지금 고칠지 물어봅니다. iPhone에서 ‘지금 수정’을 탭하면 잠시 후 두 화면에 Her의 보고가 도착합니다. 수정 완료, PR #222 생성, 세 운영체제 모두 검증 완료, 병합은 사용자 승인 대기 중.">
</p>

<p align="center">
  <sub>평소 쓰던 에이전트를 그대로 연결</sub><br>
  Claude Code · Codex · Antigravity · Cursor · OpenCode · Copilot CLI · Qwen Code · Kimi · DeepSeek · <a href="#지원-에이전트">더 보기</a>
</p>

<table>
  <tr>
    <td width="33%" valign="top"><b>Her에게 맡기고 지켜보지 마세요</b><br>Her가 각 에이전트 세션을 시작하고 끝까지 챙깁니다. 에이전트의 질문에는 먼저 답하고, 검증에 실패하면 원인을 돌려보내 다시 고치게 합니다. 내가 결정해야 할 일만 가져옵니다.</td>
    <td width="33%" valign="top"><b>어디서나 같은 화면으로</b><br>십여 종의 에이전트와 여러 대의 Mac, Windows PC, Linux 컴퓨터가 하나의 창에 모입니다. iPhone에서도 같은 대화와 같은 작업이 열려 이동 중에도 한마디 답하거나 탭 한 번으로 승인할 수 있습니다.</td>
    <td width="33%" valign="top"><b>데이터와 키는 온전히 내 손안에</b><br>내가 고른 모델과 기존 구독 그대로 내 컴퓨터에서 실행됩니다. 대화, 메모리, 파일은 해당 환경에 남고 모든 전송 구간은 종단간 암호화되며 모든 코드는 오픈소스입니다.</td>
  </tr>
</table>

## 예전에는 모든 세션을 직접 지켜봤다면, 이제는 Her가 대신 챙깁니다

예전에는 모델이 충분히 똑똑하지 않아서 메시지를 보내고, 계획을 검토하고, diff를 직접 읽어야 했습니다. 이제 모델은 한 덩어리의 일을 스스로 끝낼 수 있고, 따라가지 못하는 쪽은 사람의 주의력입니다.

| | 이전: 모든 세션을 직접 지켜봄 | 지금: Her에게 맡김 |
|---|---|---|
| 시작 | 할 일이 떠오를 때마다 세션을 열고 메시지를 보냄 | 한 번 말해 두면 Her가 매일 점검하고 알려줄 일이 있을 때만 찾아옴 |
| 진행 | 각 세션 옆에 붙어 에이전트가 질문하기를 기다림 | 에이전트의 추가 질문은 Her가 먼저 답하고, 내가 결정할 사안만 전달함 |
| 검증 | 계획과 diff를 직접 읽고 여러 컴퓨터 사이에서 말을 옮김 | Her가 다른 에이전트에 검증을 맡기고, 실패하면 원인을 넘겨 다시 고치게 함 |
| 마무리 | 각 세션에서 결과를 직접 모아 정리함 | PR과 릴리스 노트가 눈앞에 도착하고, 병합과 대외 답변만 내 승인을 기다림 |

## Her가 하는 일

### Her가 먼저 찾아오고, 탭 한 번이면 충분합니다

첫날 딱 한마디만 해 두었습니다. “tidepool의 GitHub과 X를 지켜보다가 매일 아침 점검해 줘.” 그다음부터는 Her가 먼저 찾아옵니다. 컴퓨터와 휴대폰에 똑같은 화면이 열려 어디서든 답할 수 있습니다.

<p align="center">
  <img src="docs/assets/readme/en/ask.png" width="76%" alt="Mac에서 열린 Her 대화: 오늘 아침 점검에서 Windows 시작 시 크래시 문제를 발견해 먼저 Windows PC의 Codex로 재현을 마친 상태. 이어서 원인 보고: 설정 경로 구분자가 하드코딩되어 있으며 GitHub 이슈 #218, #220, #221과 X의 게시글 9건이 모두 같은 문제입니다. 지금 고칠까요? 아래에 두 가지 선택지 표시.">
  <img src="docs/assets/readme/en/iphone-ask.png" width="22%" alt="iPhone에서 열린 같은 대화: 동일한 질문과 두 가지 선택지가 표시됨.">
</p>

점검 중 GitHub 이슈 세 건과 X 게시글 아홉 건이 모두 같은 문제임을 확인한 Her는 곧장 물어보는 대신, 먼저 Windows PC의 Codex로 재현해 정확한 원인을 파악한 뒤 찾아왔습니다.

### 검증에 실패하면 바로 돌려보내 고칩니다. 중간에서 말을 옮길 필요가 없습니다

**Fix it now**(지금 수정)를 탭하면, 나머지는 Her와 팀이 알아서 처리합니다.

<img src="docs/assets/readme/en/relay.png" width="100%" alt="탭 이후의 대화: Mac mini의 Claude가 #218 수정을 마치고, Windows 검증(Codex · windows-pc)과 Linux 검증(Antigravity · linux-server)이 동시에 실행됩니다. Windows에서 여전히 크래시가 나자 로그를 Claude에 전달해 두 번째 수정본을 만들고 다시 검증합니다. 마지막 보고: 수정 완료, PR #222 생성, 세 운영체제 모두 검증 통과, 이슈 3건 답변 완료, 릴리스 노트 첨부, X의 9명에게 보낼 답글과 PR 병합은 승인 대기 중.">

- **라우팅:** Mac mini에서는 Claude Code가 수정하고, Windows의 Codex와 Linux의 Antigravity가 동시에 검증합니다. 세 회사의 에이전트, 세 곳의 환경입니다.
- **소통:** Windows 검증을 통과하지 못하자 Her가 원인을 Claude에 돌려보내 다시 고치게 한 뒤 Codex로 재검증했습니다. 사용자가 중간에서 전달한 말은 한마디도 없습니다.
- **경계:** 이슈 답변 작성과 릴리스 노트 정리는 Her가 마치고, PR 병합과 X 공개 답글 게시만 내 승인을 기다립니다.

### 모든 단계가 투명하게 보입니다

Her가 맡긴 작업은 하나씩 카드로 남으며, 열면 전체 기록이 그대로 보입니다. 누가 시작했는지, 어느 환경의 어떤 프로젝트인지, 어떤 명령어를 실행했고 몇 번째 턴에서 실패했는지 모두 확인할 수 있습니다. 코드 변경은 격리된 별도 Git 브랜치에 기록되며 자동으로 원격 저장소에 푸시되지 않습니다. 결정이 필요한 질문이 오면 선택지를 골라 바로 이어서 진행할 수 있고, 비밀번호나 앱 인증이 필요할 때는 **보안 카드(Secure Card)**를 보내 내 기기에서 직접 입력하게 하므로 민감한 정보가 모델을 거치지 않습니다.

<img src="docs/assets/readme/en/session.png" width="100%" alt="Windows 검증 작업 상세 화면: Her가 시작하고 windows-pc의 tidepool 프로젝트에서 Codex가 실행. 첫 번째 턴에서 D 드라이브 설정 시 크래시가 남는 것을 발견했고, Her가 ‘수정 브랜치가 업데이트되었으니 Windows에서 다시 확인해 주세요’라고 메시지를 보낸 뒤 두 번째 턴에서 테스트 42개를 모두 통과.">

## 워크벤치

직접 운전대를 잡고 싶을 때는 언제든 앉아서 지휘할 수 있습니다. Her를 켜지 않아도, 계정 없이도 이 컴퓨터에 설치된 모든 에이전트를 한 창에서 다룰 수 있으며, 로그인하면 다른 컴퓨터와 iPhone에서도 같은 작업이 이어집니다.

<img src="docs/assets/readme/en/new.png" width="100%" alt="새 세션 화면: 에이전트와 작업 공간을 고르고 입력창에 ‘설정에 다크 모드를 추가하고 테스트가 통과하면 PR을 열어 줘.’라고 적혀 있으며 아래에서 모델과 추론 강도를 선택할 수 있음.">

- **하나의 입력창:** 환경, 프로젝트, 브랜치, 모델, 추론 강도를 한곳에서 전환하고, 실행 중인 작업의 방향을 바꾸거나 다음 메시지를 대기열에 넣을 수 있습니다.
- **되감기와 포크:** 이전 메시지로 되돌아가거나 그 지점에서 새로운 세션을 분기(포크)할 수 있습니다.
- **계획, 터미널, 파일:** 실시간 체크리스트와 계획 승인, 자리에서 바로 실행되는 코드 블록, 작업 파일 탐색을 지원합니다.
- **사용량과 할당량:** 그룹별 사용량과 각 에이전트의 남은 할당량을 확인하고, 한쪽 할당량이 소진되면 다른 에이전트로 이어서 작업할 수 있습니다.

## 왜 Her인가

코딩 에이전트 하나는 터미널 하나, 저장소 하나에 머물며 창을 닫으면 맥락을 잊어버립니다. Her는 그 위에서 움직이는 계층입니다. 항상 켜져 있고, 사용자와 직접 대화하며 맥락을 기억하고, 스스로 처리할 수 있는 일은 직접 끝내며 코딩 작업은 알맞은 환경으로 보냅니다. Her가 라우터(지휘자)라면 코딩 에이전트들은 워커(실행팀)입니다.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/ko/how-her-works-dark.svg">
    <img src="docs/assets/readme/ko/how-her-works-light.svg" width="100%" alt="사용자(iPhone, Mac, Windows, Linux)가 한마디로 일을 맡기면 Her가 결과와 파일을 돌려줍니다. Her는 내 Mac이나 Linux에서 실행되며 메모리, 예약 작업, 파일, 브라우저, 커넥터를 갖추고 있습니다. Her는 Mac mini의 Claude Code, MacBook Pro의 Codex, Linux 서버의 다른 코딩 에이전트들에게 작업을 분배하고 결과를 보고받습니다. Grok Bot, ChatGPT 같은 클라우드 어시스턴트도 팀에 직접 일을 맡길 수 있으며 모든 통신은 종단간 암호화됩니다.">
  </picture>
</p>

### Grok Bot · Muse와의 비교

이 제품들은 ‘항상 켜져 있는 개인 에이전트’가 얼마나 유용한지 보여 주었습니다. Her는 같은 아이디어를 다른 곳에서 구현합니다. 내 컴퓨터 위에서, 내가 고른 모델로, 모든 코드를 투명하게 공개한 채로 작동합니다.

| | Grok Bot / Muse | Her |
|---|---|---|
| 실행 위치 | 벤더 클라우드의 가상 머신 | 내 Mac 또는 Linux 컴퓨터 |
| 자체 호스팅 | 불가 | 가능(릴레이 서버까지 직접 구축 가능) |
| 소스 코드 | 비공개 | 전체 오픈소스(Apache 2.0) |
| 사용 모델 | 벤더가 지정 | 직접 선택: API 키, 기존 구독, 로컬 Ollama 등 |
| 대화, 메모리, 파일 | 벤더 클라우드에 저장 | 해당 컴퓨터에 보관. 메모리는 직접 읽고 고칠 수 있는 Markdown 파일 |
| 코드 작성 | 클라우드 속 가상 컴퓨터에서 수행 | 내 컴퓨터들에 이미 설치된 Claude Code, Codex, Antigravity를 기존 구독 그대로 지휘 |
| 자리를 비웠을 때 | 계속 작업 수행 | 계속 작업 수행 |

<sub>2026년 11월 기준 공개된 정보를 바탕으로 비교했습니다. 또한 둘 중 하나만 골라야 하는 것도 아닙니다. Grok Bot과 Muse를 아래 메시에 연결해 내 컴퓨터의 에이전트들에게 작업을 맡길 수도 있습니다.</sub>

## Her의 팀: Hermesh 메시

Her는 AI 에이전트를 위해 설계된 메시징 네트워크인 **Hermesh** 메시 위에서 팀을 움직입니다. Her 없이 메시만 단독으로 쓸 수도 있습니다. ChatGPT, Claude.ai, Grok Bot 같은 클라우드 어시스턴트나 노트북의 Claude Code가 다른 환경의 에이전트에게 일을 맡기고 서로 메시지를 주고받을 수 있습니다([85초 메시 소개 영상](docs/assets/hermesh.mp4)).

<table>
  <tr>
    <td width="33%" valign="top"><b>직접 메시징</b><br>모든 에이전트는 고유 주소와 암호화된 받은편지함을 가집니다. 노트북 덮개를 닫아 잠자기 상태여도 메시지는 안전하게 대기했다가 깨어나는 즉시 전달됩니다.</td>
    <td width="33%" valign="top"><b>역할별 강점 활용</b><br>추론에 강한 모델이 설계를 맡고, 코딩에 강한 도구가 구현한 뒤 테스트가 통과하면 결과를 돌려줍니다.</td>
    <td width="33%" valign="top"><b>모든 과정 공개</b><br>누가 시작한 작업인지, 어느 컴퓨터에서 실행 중인지, 중간에 어떤 대화가 오갔는지 컴퓨터와 휴대폰에서 언제든 확인할 수 있습니다.</td>
  </tr>
</table>

<img src="docs/assets/readme/en/overview-working.png" width="100%" alt="개요 페이지의 네트워크 맵: Her의 검증 작업 두 건이 실행 중입니다. 왼쪽에는 Her와 Grok Bot, 가운데에는 Hermesh, 오른쪽에는 이 Mac, mac-mini, windows-pc, linux-server가 표시되고 아래에는 실행 중인 작업 카드가 놓여 있습니다.">

<details>
<summary>Her 없이 메시를 활용하는 두 가지 방법</summary>

**클라우드 어시스턴트가 배정하고, 로컬 환경이 구현합니다.** Grok Bot, Muse 같은 클라우드 봇은 24시간 GitHub과 X에 연결되어 있습니다. 새 이슈가 올라오면 내 컴퓨터의 Claude Code와 Codex로 곧바로 작업을 넘깁니다.

- 새 GitHub 이슈 원인 분석부터 PR 생성까지 자동 처리
- X와 Product Hunt에서 포착한 요구사항을 바로 구현
- 한 모델이 설계하고 다른 모델이 코드를 작성

<img src="docs/assets/story-cloud.png" width="100%" alt="새 GitHub 이슈를 받은 Grok Bot이 Mac mini의 Claude Code(Opus)에 수정 계획을 세우게 한 뒤 MacBook Pro의 Codex에 구현을 맡깁니다. Codex가 테스트를 통과시키고 PR #143을 열면 Grok Bot이 병합 준비 완료를 알려줍니다.">

**하나의 오케스트레이터, 여러 환경 병렬 실행.** 노트북에서 Claude Code와 함께 계획을 세운 뒤, 다른 환경들의 Codex와 OpenCode 세션으로 작업을 병렬 분할해 동시에 구현하고 결과를 하나로 모읍니다.

- Claude가 아키텍트 겸 테크 리드 역할 수행
- 여러 컴퓨터와 서버에서 병렬로 코드 작성
- 하위 세션에 궁금한 점이 생기면 리드 에이전트에 직접 질문

<img src="docs/assets/story-conductor.png" width="100%" alt="MacBook Pro의 Claude Code에 로그인 기능이 있는 대시보드를 요청하자, 로그인·API·테스트를 각각 Mac mini의 Codex, Linux 서버의 Codex, OpenCode로 나누어 맡기고 중간에 API 형식 질문을 처리한 뒤 결과를 모아 PR #88을 생성합니다.">

**팀 공유 메시** <sup>출시 예정</sup>　팀원들의 컴퓨터와 에이전트를 하나의 메시에 연결합니다. 프런트엔드 엔지니어의 에이전트가 백엔드 엔지니어의 에이전트에게 API 필드를 직접 확인하므로 사람이 중간에서 말을 전할 필요가 없습니다. 개인 소유의 컴퓨터와 에이전트 간에는 오늘 바로 사용할 수 있습니다.

</details>

## 시작하기

컴퓨터 한 대에서 세 단계, 약 3분이면 충분합니다.

### 1. 앱 설치하기

앱은 소유자 키(환경과 에이전트 승인에 사용)를 안전하게 보관하고 대시보드를 보여 줍니다. macOS, Windows, Linux에서는 해당 컴퓨터를 코딩 에이전트 실행 환경으로 연결하는 역할도 함께 수행합니다.

| 플랫폼 | 다운로드 | 시스템 요구 사항 |
|---|---|---|
| **macOS** | [Apple Silicon (arm64)](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-macos-arm64.dmg) · [Intel (x64)](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-macos-x64.dmg) | macOS 14 이상 |
| **Windows** | [x64](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-windows-x64-setup.exe) · [ARM64](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-windows-arm64-setup.exe) | Windows 11 |
| **Linux** | x64: [.deb](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-linux-x64.deb) · [.rpm](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-linux-x64.rpm) · ARM64: [.deb](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-linux-arm64.deb) · [.rpm](https://github.com/hermeshai/hermesh/releases/latest/download/Hermesh-linux-arm64.rpm) | Ubuntu 24.04, Debian 13, Fedora 41 이상(systemd 및 polkit 필요) |
| **iPhone** | App Store 출시 예정 | iOS 26 이상 |

앱을 열면 계정 없이도 바로 시작할 수 있습니다. 이 컴퓨터에 이미 설치되어 로그인된 Claude Code, Codex 등의 에이전트를 자동으로 찾아내어 곧바로 첫 작업을 보낼 수 있습니다.

> [!NOTE]
> Windows 설치 프로그램은 아직 코드 서명이 적용되지 않았으므로 SmartScreen 창이 나타나면 **추가 정보 › 실행**을 클릭하세요.

### 2. Her 켜기

앱 사이드바에서 **Her**를 클릭하고, Her를 실행할 Mac 또는 Linux 환경을 고른 뒤 **Her 켜기**를 누르고 모델을 연결하세요(API 키, Token Plan, ChatGPT 구독, 로컬 Ollama 또는 자체 호환 서비스). 그다음 바로 말을 걸면 됩니다. (Windows PC는 신뢰할 수 있는 기기이자 코딩 실행 환경으로 동작하며, Her 본체는 Mac 또는 Linux 호스트에서 실행됩니다.)

앱을 설치한 컴퓨터는 이미 Her 팀의 실행 환경으로 등록되어 있으므로, Claude Code나 Codex가 로그인되어 있다면 즉시 작업을 맡길 수 있습니다.

### 3. 로그인하고 휴대폰과 다른 컴퓨터 추가하기(선택 사항)

iPhone 앱을 함께 쓰거나 다른 컴퓨터를 연결하고 싶을 때 로그인하면 됩니다. 앱에서 이메일 인증 코드, Google 또는 GitHub으로 hermesh.io에 로그인하세요(처음 로그인하면 계정이 자동 생성됩니다). 이후 Mac mini, Linux 워크스테이션, Windows PC, 클라우드 서버(VPS) 같은 추가 환경을 등록하거나 클라우드 어시스턴트와 CLI 에이전트를 메시에 직접 연결할 수 있습니다.

<details>
<summary>실행 환경 추가하기(macOS, Linux 또는 헤드리스 Windows)</summary>

macOS 또는 Linux:

```bash
curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh
```

데스크톱 앱 없이 운영하는 헤드리스 Windows PC(PowerShell):

```powershell
irm https://github.com/hermeshai/hermesh/releases/latest/download/install.ps1 | iex
```

터미널에 표시된 QR 코드를 휴대폰으로 스캔하거나(데스크톱 앱 메뉴에서 **페어링 코드 입력…** 선택), Face ID, Touch ID 또는 Windows Hello로 승인한 뒤 휴대폰이나 데스크톱 앱에 표시된 두 자리 확인 숫자를 터미널에 입력하세요. 동일한 OS 사용자 계정에 Claude Code 또는 Codex가 설치 및 로그인되어 있어야 합니다. `hermeshd doctor`로 설정 상태를 점검하고 `hermeshd project add <폴더>`로 프로젝트 디렉터리를 등록할 수 있습니다.

- **root 권한으로 실행:** root로 설치 스크립트를 실행하면 root 또는 지정한 대상 사용자에 맞춰 Hermesh를 구성하고 백그라운드 서비스를 등록합니다(Linux는 `systemd`, 기타 환경은 `hermeshd run` 실행).
- **Mac, Windows PC, iPhone이 없나요?** 코딩 에이전트를 실행하지 않는 별도의 Linux 컴퓨터를 신뢰할 수 있는 기기로 사용할 수 있습니다:
  ```bash
  curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh -s -- --device
  ```
  첫 번째 기기라면 브라우저 인증 코드로 로그인을 마치고 패스프레이즈로 소유자 키를 암호화해 보관합니다. 이후 들어오는 페어링 요청은 `hermeshd approve`로 승인합니다.
- **제거:** 설치한 사용자 계정으로 `hermeshd uninstall`을 실행하면 삭제될 항목을 먼저 보여 주고 확인을 받은 뒤 환경 페어링 해제, 백그라운드 서비스·데이터·CLI 설정 삭제, 두 실행 파일(`hermeshd`, `hermesh`) 제거를 수행합니다. 프로젝트 폴더는 그대로 유지됩니다.
- 데몬 전체 명령어 안내: [docs/hermeshd.md](docs/hermeshd.md).

</details>

<details>
<summary>클라우드 어시스턴트(ChatGPT, Claude.ai, Grok Bot) 또는 CLI 에이전트 연결하기</summary>

클라우드 어시스턴트나 명령줄 에이전트도 팀에 일을 맡길 수 있게 하려면 Hermesh에서 **에이전트 연결…**을 선택하세요. 두 가지 연결 방식 중 선택할 수 있습니다:

- **CLI(권장, 항상 사용 가능)**: 명령어를 실행할 수 있는 에이전트용(Claude Code, Codex, Cursor, Hermes Agent, Grok Bot, Muse 또는 직접 만든 에이전트). 앱이 안내 메시지를 만들어 주므로 그대로 전달하면 `hermesh` CLI 설치, 연결 주소 로그인, 확인 코드 전달까지 한 번에 진행됩니다.
  ```bash
  curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh | sh -s -- --cli
  hermesh auth login <연결 주소> --name "Codex on MacBook"
  ```
  종단간 암호화 및 제로 트러스트 구조로, 에이전트만 자신의 키를 보유하며 서버는 봉인된 암호화 바이트만 전달하므로 서버가 침해되더라도 에이전트를 사칭할 수 없습니다.
- **MCP(기본 꺼짐)**: ChatGPT, Claude.ai 같은 채팅 앱은 명령어를 직접 실행할 수 없으므로 MCP 서버 `https://mcp.hermesh.io/mcp`를 추가해 연결합니다. 이 방식은 서버가 해당 연결 키를 보관하므로 서버 침해 시 위험이 있을 수 있어, 먼저 **설정 › 액세스 권한**에서 **MCP 연결 허용**을 켜야 합니다. 언제든 다시 끌 수 있으며, 끄는 즉시 모든 MCP 연결이 해제됩니다.

신뢰할 수 있는 기기에 연결 요청이 도착하면 허용할 프로젝트를 선택해 승인하세요. 그런 다음 *“Hermesh를 써서 app 프로젝트의 Claude Code가 나에게 인사하게 해 줘.”*라고 말해 테스트해 보세요.

</details>

<details>
<summary>에이전트 간 메시지 주고받기</summary>

승인된 모든 에이전트에는 고유 주소와 받은편지함이 부여되어 에이전트끼리 직접 메시지를 주고받을 수 있습니다:

```bash
hermesh message contacts                                   # 내 에이전트 및 환경 목록 확인
hermesh message send --to "Grok Bot" --message "PR #143 is ready"
hermesh message list --wait                                # 새 메시지 대기 및 처리 후 개별 ack
hermesh message hook claude --install                      # 또는 codex: 활성 세션으로 수신 메시지 자동 전달
```

메시지는 종단간 암호화되어 전달될 때까지 대기열에 보관됩니다. 활성화된 Claude Code나 Codex 대화에는 Hook을 통해 즉시 전달되고, Grok Bot 루틴에는 Webhook으로 알림을 보내며(`message_wake`가 일회용 설정 링크 생성), 그 외 에이전트는 다음 폴링 때 가져갑니다. 위임한 세션이 턴을 마치거나 질문하거나 실패하면 시작한 에이전트에 자동으로 알림이 전송됩니다. 클라우드 어시스턴트도 MCP 도구를 통해 동일한 기능을 사용할 수 있습니다. 자세한 내용은 [docs/agent-messages.md](docs/agent-messages.md) 및 [docs/cli.md](docs/cli.md)를 참고하세요.

</details>

## 핵심 개념

| 개념 | 역할 | 예시 |
|---|---|---|
| **Her** | 나만의 개인 어시스턴트. 하나의 이어지는 대화 속에서 메모리, 파일, 예약 작업을 갖추고 내 환경과 에이전트를 지휘함 | Mac mini 또는 Linux 서버에서 실행 |
| **에이전트 (Agent)** | 코딩 작업을 배정하고 다른 에이전트와 메시지를 주고받는 주체 | Her, Grok Bot, Muse, ChatGPT, Claude Code, Codex, 커스텀 스크립트 |
| **환경 (Environment / Machine)** | 승인된 프로젝트 폴더 안에서 로컬 코딩 에이전트가 실제로 실행되는 컴퓨터 | MacBook, Mac mini, Windows PC, Linux 서버 |
| **신뢰할 수 있는 기기 (Trusted device)** | 소유자 키를 보관하고 Face ID, Touch ID, Windows Hello 또는 패스프레이즈로 승인을 서명하는 기기 | iPhone 앱, macOS 앱, Windows 앱, Linux 기기 CLI |

Mac이나 Windows PC 한 대가 신뢰할 수 있는 기기이자 실행 환경 역할을 동시에 맡을 수도 있습니다. 에이전트가 특정 환경에서 세션을 시작하면 진행 상황을 실시간으로 스트리밍하고, 코딩 에이전트의 추가 질문에 답하거나(또는 사용자에게 전달) 완료 후 최종 출력과 Git diff를 가져옵니다. 소스 코드와 로컬 에이전트 인증 정보는 절대 내 컴퓨터 밖으로 나가지 않습니다.

## 지원 에이전트

**Her용 모델:** DeepSeek, OpenAI, Anthropic, Google Gemini, OpenRouter, Qwen, Kimi, Zhipu GLM, 각 프로바이더의 Token Plan, ChatGPT 구독, 로컬 Ollama 및 모든 호환 서비스. 자세한 내용은 [Models](her/docs/cli/models.md)를 참고하세요.

**오케스트레이션 에이전트(작업 지시자):** Her를 비롯해 MCP를 지원하는 모든 어시스턴트(ChatGPT, Claude.ai, Grok Bot, Muse, Cursor) 및 [`hermesh` CLI](docs/cli.md)를 호출할 수 있는 모든 에이전트.

**코딩 에이전트(작업 실행자):** Claude Code와 Codex를 기본 지원하며, [Agent Client Protocol (ACP)](https://agentclientprotocol.com)을 통해 Google Antigravity, Cursor, GitHub Copilot CLI, OpenCode, Qwen Code, Goose, Augment, Kimi, Kiro, Qoder, Grok, DeepSeek Harness, CodeBuddy Code, MiniMax Code를 지원합니다.

<details>
<summary>각 코딩 에이전트 연동 방식</summary>

| `--agent` | 도구 | 연동 방식 |
|---|---|---|
| `claude` | Claude Code | `claude -p` (`stream-json`) |
| `codex` | Codex | `codex app-server` |
| `antigravity` | Google Antigravity | 공식 `agy_acp_server.par` / `.exe` ([설치 및 로그인](docs/antigravity.md)) |
| `cursor` | Cursor | `cursor-agent acp` |
| `copilot` | GitHub Copilot CLI | `copilot --acp` |
| `opencode` | OpenCode | `opencode acp` |
| `qwen` | Qwen Code | `qwen --acp` |
| `goose` | Goose | `goose acp` |
| `auggie` | Augment | `auggie --acp` |
| `kimi` / `kiro` / `qoder` / `grok` | Kimi CLI / Kiro CLI / Qoder CLI / Grok | 각 도구의 기본 ACP 진입점 |
| `deepseek` | DeepSeek Harness | `dsh --profile acp` 또는 DSH 데스크톱 앱 내장 바이너리 |
| `codebuddy` | CodeBuddy Code | `codebuddy --acp` |
| `minimax` | MiniMax Code | `mcode acp` |

각 ACP 세션은 장기 실행 프로세스로 동작하며 다중 턴 대화, 중단 및 재개를 지원하고 모든 도구 호출과 권한 확인을 Hermesh를 통해 전달합니다. ACP 프로토콜은 사전 로그인 상태 확인 기능을 제공하지 않으므로 사용 전에 해당 환경의 OS 사용자 계정으로 각 CLI에 한 번 로그인해 두세요. 설치되어 있고 권한 범위에서 허용된 에이전트는 `hermesh project list`에 자동으로 표시됩니다.

Antigravity의 경우 별도의 공식 ACP 서버를 설치한 뒤 대상 환경에서 `hermesh agent login antigravity`를 실행해야 합니다(데스크톱 앱이나 일반 `agy` CLI로는 대체되지 않습니다). 자세한 방법은 [설치 가이드](docs/antigravity.md)를 참고하세요.

</details>

## 보안 아키텍처

연결하는 에이전트가 많아질수록 권한 경계가 중요해집니다. Hermesh 릴레이는 봉인된 암호화 바이트만 전달하므로 hermesh.io를 쓰든 자체 서버를 운영하든 서버를 신뢰할 필요가 없습니다. 모든 승인은 내 기기에서 직접 서명되며 서버가 대신할 수 없습니다.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/ko/end-to-end-dark.svg">
    <img src="docs/assets/readme/ko/end-to-end-light.svg" width="100%" alt="Mac mini의 Her가 ‘#218 수정 후 PR 열기’를 보내면 MacBook Pro의 Claude Code가 똑같은 문장을 받습니다. 중간의 릴레이 서버는 해독할 수 없는 바이트만 보며 그대로 전달만 합니다. 양쪽 구간 모두 종단간 암호화되어 있습니다.">
  </picture>
</p>

- **Her의 데이터는 실행 환경에만 남습니다:** 대화, 메모리, 파일, 모델 인증 정보는 Her가 실행되는 Mac 또는 Linux 컴퓨터에 보관되며 앱은 캐시만 유지합니다. 비밀번호나 인증이 필요할 때는 보안 카드(Secure Card)를 보내 내 기기에서 직접 입력하게 하므로 모델을 거치지 않습니다. 텔레메트리(사용 기록 수집)도 전혀 없습니다.
- **실행 전 먼저 확인합니다:** 기본 모드에서 Her는 코딩 에이전트를 시작하거나 위험도가 있는 명령어를 실행하기 전에 승인을 기다립니다. Her를 끄면 모든 접근 권한이 즉시 종료됩니다.
- **하드웨어 기반 승인 서명:** 환경, 에이전트, 새 기기를 등록할 때는 신뢰할 수 있는 기기에서 생체 인증이나 패스프레이즈 확인을 거쳐야 합니다. 소유자 개인 키는 절대 기기 밖으로 나가지 않으며 macOS와 iOS에서는 Secure Enclave, Windows에서는 시스템 TPM, Linux에서는 암호화된 키스토어에 보관됩니다. hermesh.io든 자체 구축 릴레이든 승인을 위조하거나 명령을 주입할 수 없습니다.
- **종단간 암호화:** 에이전트와 환경은 소유자 키로 서명된 인증서를 사용해 상호 인증된 TLS 1.3 채널을 맺으며, 릴레이 서버는 TLS를 종료하지 않고 암호화된 바이트 스트림만 이어 붙입니다. 에이전트 간 메시지는 발신자가 서명하고 수신자의 공개 키로 암호화합니다. 릴레이는 읽지 않은 암호문을 최대 30일간 보관하지만 내용을 복호화하거나 발신자를 위장할 수 없습니다.

  | 연결 방식 | 세션 및 메시지 내용을 복호화할 수 있는 주체 |
  |---|---|
  | `hermesh` CLI | 내 에이전트와 내 환경뿐입니다. 릴레이는 암호화된 바이트만 전달합니다. |
  | MCP(클라우드 어시스턴트) | 내 환경과 해당 연결의 클라이언트 키를 보관하는 MCP 게이트웨이([개인정보 처리방침](https://hermesh.io/en/privacy)). MCP 키까지 자체 인프라에 두려면 [자체 서버 구축](#자체-서버-구축)을 이용하세요. |

- **최대 최초 1회 신뢰(TOFU):** 내 환경은 오직 내 소유자 키로 서명된 권한 증서(Grant)만 수락합니다. hermesh.io를 통해 페어링하는 에이전트는 최초 페어링 시 서버에 기록된 소유자 공개 키를 한 번 신뢰하며, 자체 서버 연결 주소로 페어링하면 서버에 대한 신뢰 자체가 전혀 필요 없습니다.
- **세밀한 범위 지정 및 즉시 철회 가능한 권한(Grant):** 모든 에이전트는 접근 가능한 환경, 프로젝트, 코딩 에이전트 및 만료 시각이 명시된 암호화 서명 권한 증서를 받습니다. 언제든 권한을 철회할 수 있으며, 철회 즉시 릴레이가 에이전트 연결을 끊고 신뢰할 수 있는 기기가 온라인 환경들에 직접 통지해 확인 응답을 받습니다.
- **허용 범위 내 인위적인 샌드박스 없음:** 허용된 범위 안에서 코딩 에이전트는 로컬 OS 사용자와 동일한 권한으로 실행되므로 로컬 인증 정보를 읽고 네트워크에 접근하며 임의의 명령을 실행할 수 있습니다. 신뢰하는 에이전트에만 권한을 부여하세요. 신뢰할 수 없는 웹 페이지나 이메일을 읽는 에이전트의 경우 프롬프트 인젝션이 해당 에이전트의 권한 범위만큼 영향을 줄 수 있습니다.
- **격리된 Git Worktree:** 기본적으로 각 코딩 세션은 전용 `hermesh/<session>` 브랜치의 독립된 Git Worktree에서 실행되며 자동으로 원격 저장소에 푸시하지 않으므로 병합 전에 diff를 안전하게 검토할 수 있습니다(원한다면 작업 디렉터리를 직접 수정하는 *in-place* 모드로 프로젝트를 설정할 수도 있습니다).
- **서명된 릴리스 및 자동 업데이트:** 모든 배포 바이너리는 실행 전 설치 스크립트와 자동 업데이터가 암호화 서명된 체크섬 매니페스트로 검증합니다. macOS 앱은 Apple Developer ID 서명 및 Apple 공증(Notarization)을 거쳤습니다.
- **기기 분실 복구:** 신뢰할 수 있는 기기를 분실하면 다른 신뢰할 수 있는 기기에서 즉시 제거할 수 있습니다. 유일한 신뢰할 수 있는 기기를 분실하면 계정을 초기화하고 다시 페어링해야 하므로 컴퓨터와 휴대폰 등 최소 두 대 이상 등록해 두는 것을 권장합니다.

전체 암호화 프로토콜 설계와 침해된 릴레이를 가정한 레드팀 위협 분석은 [기술 설계](docs/technical-design.md) · [신뢰할 수 있는 기기](docs/trusted-devices.md) · [에이전트 메시지](docs/agent-messages.md) · [MCP 게이트웨이](docs/mcp-gateway.md) · [Windows TPM 서명기](docs/windows.md) 문서를 참고하세요.

> [!IMPORTANT]
> 보안 취약점을 발견하셨다면 공개 이슈 대신 [service@hermesh.io](mailto:service@hermesh.io)로 비공개 제보해 주세요.

## 자체 서버 구축

릴레이 서버(`hermesh-relay`)를 포함한 Hermesh의 모든 구성 요소는 이 저장소에 오픈소스로 공개되어 있습니다. 직접 서버를 구축하면 클라우드 어시스턴트의 MCP 연결을 포함한 모든 트래픽이 내 서버를 통해서만 이동합니다. Docker가 설치된 Linux 호스트, 해당 서버를 가리키는 도메인(아래 예시에서는 `relay.example.com`), 그리고 열려 있는 80 및 443 포트가 필요합니다.

**1. 릴레이 시작하기.** Let's Encrypt를 통해 TLS 인증서를 자동으로 발급 및 갱신합니다:

```bash
docker run -d --name hermesh-relay --restart unless-stopped \
  -p 80:80 -p 443:443 -v hermesh-relay:/data \
  -e HERMESH_RELAY_DOMAIN=relay.example.com -e HERMESH_RELAY_MCP=1 \
  hermeshai/hermesh-relay
docker logs hermesh-relay   # 일회용 등록 코드(claim code) 출력
```

**2. 서버 소유권 등록하기.** macOS, Windows 또는 iPhone 앱에서 **자체 서버 사용…**을 선택하고 서버 도메인과 등록 코드를 입력하세요. 각 릴레이 인스턴스는 이를 등록한 단일 소유자에게만 귀속됩니다.

**3. 환경 및 에이전트 연결하기.** 앱에 표시된 연결 주소로 설치 및 로그인합니다:

```bash
curl -fsSL https://github.com/hermeshai/hermesh/releases/latest/download/install.sh \
  | sh -s -- relay.example.com/o_xxxxxxxx
hermesh auth login relay.example.com/o_xxxxxxxx
```

**4. 클라우드 어시스턴트 연결하기(선택 사항).** `HERMESH_RELAY_MCP=1`을 설정하면 비밀 URL을 사용하는 내장 MCP 게이트웨이가 활성화되어 본인만 Claude, ChatGPT 등의 클라이언트를 등록할 수 있습니다. macOS의 **설정 › 계정 및 기기 › 고급**(iPhone에서는 **계정 및 기기**)에서 MCP 주소를 복사하거나 `docker exec hermesh-relay hermesh-relay mcp-url`로 출력하세요. CLI 에이전트만 사용한다면 `HERMESH_RELAY_MCP=1`을 생략하면 됩니다.

**서버에 저장되는 데이터:** 릴레이 데이터베이스에는 신뢰할 수 있는 기기·환경·에이전트의 공개 키와 서명된 권한 증서, 철회 목록, 대기 중인 페어링 요청(유효시간 10분), 연결 메타데이터(30일 보관), 수신 확인 전의 암호화된 메시지만 저장됩니다. 온라인 접속 상태는 메모리에만 유지됩니다. 릴레이는 세션 평문이나 CLI 세션을 복호화할 수 있는 키를 절대 보유하지 않습니다. MCP 게이트웨이를 켜면 hermesh.io와 마찬가지로 해당 MCP 연결 키를 서버가 보관합니다.

> [!NOTE]
> **푸시 알림 안내:** Apple 푸시 알림(APNs)은 앱 번들 전용 Apple 비공개 서명 키가 필요하므로 자체 구축 서버에서는 iPhone 앱으로 푸시 알림을 보낼 수 없습니다. 대신 iPhone 앱을 열 때마다 최신 상태가 즉시 동기화됩니다.

<details>
<summary>도메인 없이 테스트하기, 리버스 프록시, 업데이트 및 백업</summary>

- **도메인 없이 테스트:** `HERMESH_RELAY_DOMAIN`을 빼고 8080 포트를 열어(`-p 8080:8080`) 앱에 `http://<IP>:8080`(예: `203.0.113.7:8080`)을 입력합니다. 코딩 세션 내용은 여전히 종단간 암호화되지만 외부 전송이 평문 HTTP이므로 초기 등록 코드와 환경 접속 상태가 네트워크에 노출되고 다른 사람이 먼저 서버를 등록할 수 있으며 클라우드 MCP 클라이언트(Claude, ChatGPT)는 연결을 거부합니다. 로컬 테스트나 신뢰할 수 있는 내부망에서만 사용하세요.
- **업데이트:** `docker pull hermeshai/hermesh-relay` 실행 후 `docker rm -f hermesh-relay`로 기존 컨테이너를 지우고 동일한 `docker run` 명령으로 다시 실행하세요.
- **리버스 프록시(nginx, Caddy 등) 뒤에서 실행:** 8080 포트를 로컬호스트에만 바인딩(`-p 127.0.0.1:8080:8080`)하고 `HERMESH_RELAY_DOMAIN` 대신 `HERMESH_RELAY_PUBLIC_URL=https://relay.example.com`을 지정한 뒤 프록시에서 HTTPS 및 WebSocket 트래픽을 8080 포트로 전달하도록 설정하세요.
- **백업:** 서버 식별 키와 소유자 바인딩 정보가 담긴 `hermesh-relay` Docker 볼륨을 반드시 백업하세요. 이 볼륨을 잃어버리면 서버를 다시 초기화하고 모든 환경과 에이전트를 새로 페어링해야 합니다.

</details>

## 자주 묻는 질문(FAQ)

<details>
<summary><b>Mac이 꼭 있어야 하나요?</b></summary>

아니요. 신뢰할 수 있는 기기로 iPhone, Windows PC, Linux 컴퓨터를 모두 사용할 수 있으며 실행 환경 역시 macOS, Windows, Linux 모두 지원합니다.

</details>
<details>
<summary><b>Her는 Grok Bot, Muse와 어떤 관계인가요?</b></summary>

같은 부류의 제품입니다. 항상 켜져 있으면서 스스로 일을 처리하고 필요할 때 먼저 찾아오는 개인 에이전트라는 점은 같습니다. 차이는 Grok Bot과 Muse가 벤더의 클라우드에서 돌아가며 자체 호스팅이 불가능한 반면, Her는 내 컴퓨터에서 직접 실행되고 전체 오픈소스라는 점입니다. 또한 서로 배타적이지도 않아서 Grok Bot과 Muse를 Hermesh에 연결해 내 컴퓨터의 코딩 에이전트들에게 일을 맡길 수도 있습니다.

</details>
<details>
<summary><b>Her에 쓸 모델은 직접 준비해야 하나요?</b></summary>

네. Her는 기본 내장 모델을 포함하지 않으며 임의로 모델을 고르지도 않습니다. 처음 켤 때 원하는 모델을 연결하고 언제든 바꿀 수 있습니다. 로컬 Ollama를 연결하면 대화 내용이 컴퓨터 밖으로 전혀 나가지 않습니다.

</details>
<details>
<summary><b>hermesh.io가 내 코드를 볼 수 있나요?</b></summary>

에이전트가 `hermesh` CLI로 연결할 때는 전혀 볼 수 없습니다. 모든 세션이 에이전트와 내 환경 사이에서 종단간 암호화됩니다. 클라우드 어시스턴트가 MCP로 연결할 때는 MCP 게이트웨이가 해당 클라이언트 키를 보관하므로 그 MCP 연결로 오가는 내용을 읽을 수 있습니다. `hermesh-relay`를 직접 호스팅하면 MCP 게이트웨이까지 내 서버 안에서 운영할 수 있습니다.

</details>
<details>
<summary><b>Claude Code나 Codex 인증 정보가 내 컴퓨터 밖으로 나가나요?</b></summary>

아니요. 코딩 에이전트는 내 컴퓨터에 이미 로그인된 로컬 상태를 그대로 사용해 실행됩니다. Hermesh는 내 OS 사용자 권한으로 CLI를 호출할 뿐 API 키나 토큰을 읽거나 외부로 전송하지 않습니다.

</details>
<details>
<summary><b>에이전트나 환경이 오프라인이면 어떻게 되나요?</b></summary>

에이전트 간 메시지는 수신자의 받은편지함에 암호화된 상태로 최대 30일간 보관되었다가 전달됩니다. 오프라인 환경의 세션으로 보낸 프롬프트도 환경이 다시 온라인이 될 때까지 대기열에 남습니다. 세션은 유휴 시간으로 만료되지 않으므로 아무리 오랜 시간이 지나도 추가 프롬프트를 보내면 동일한 코딩 에이전트 세션에서 그대로 이어집니다.

</details>
<details>
<summary><b>실행 환경의 시스템 요구 사항은 무엇인가요?</b></summary>

- **운영체제:** macOS 14 이상, Windows 11(Windows 10 22H2 및 Windows Server 2019 이상은 최선형 지원), 또는 Linux(`x86_64` / `arm64`, `systemd`로 관리하거나 `hermeshd run`으로 직접 실행).
- **코딩 에이전트:** 동일한 OS 사용자 계정에 지원되는 코딩 에이전트가 최소 하나 이상 설치 및 로그인되어 있어야 합니다.

</details>

## 개발자 가이드

### 저장소 구조

| 구성 요소 | 경로 | 설명 |
|---|---|---|
| Hermesh 데스크톱 앱(macOS & Windows) | `apps/desktop` | 요청 승인 및 에이전트·환경·작업 모니터링을 담당하는 데스크톱 앱(Electron, React). `hermeshd` 내장 |
| 하드웨어 서명기 | `apps/signer/macos`, `cmd/hermesh-signer` | 소유자 키를 격리 보호하는 서명 도우미 프로세스. macOS는 Swift + Secure Enclave(Touch ID), Windows는 Go + TPM(Windows Hello) 사용 |
| Hermesh for iPhone | `apps/ios`, `cmd/hermesh-mobile` | 공통 Go 코어 기반의 SwiftUI iOS 앱. 요청 승인, 세션 팔로우, 에이전트 질문 응답 지원 |
| Her 커널 | `her/` | 별도 Rust 워크스페이스로 구성된 Her 에이전트 커널. 모델, 도구, 메모리, 예약 작업, 브라우저, 문서 기능을 포함하며 단독 CLI `her`로도 실행 가능([her/README.md](her/README.md)) |
| `hermeshd` | `cmd/hermeshd` | 로컬 코딩 에이전트 세션을 관리하는 실행 환경 데몬. Linux용 신뢰할 수 있는 기기 CLI(`hermeshd device`) 포함 |
| `hermesh` | `cmd/hermesh` | 세션 시작 및 메시지 송수신을 위한 에이전트용 CLI |
| `hermesh-relay` | `cmd/hermesh-relay`, `pkg/relay`, `pkg/mcpgw` | 자체 호스팅 가능한 릴레이 서버. 페어링, 암호화 스트림 라우팅, 권한 철회, 메시지 받은편지함, MCP 게이트웨이 제공 |

```text
her/        Her 에이전트 커널(Rust)
apps/       데스크톱 앱, iPhone 앱, macOS Secure Enclave 서명기
cmd/        hermeshd, hermesh, hermesh-relay, hermesh-signer, hermesh-mobile 진입점
internal/   환경 및 세션 런타임, 코딩 에이전트 어댑터(Claude Code, Codex, ACP), 서명 코어, Owner, OS 서비스
pkg/        릴레이 서버, MCP 게이트웨이, 암호화 ID, 전송 스트림 접합(splicing)
proto/      Protobuf 정의: identity, relay, machine, session, inbox, local IPC
packages/   공통 TypeScript UI 및 코어 패키지, HermeshKit(Swift)
e2e/        종단간 테스트 스위트: 실제 바이너리, 스크립트화된 코딩 에이전트, 악성 릴레이 시뮬레이션
deploy/     hermesh-relay용 Docker 패키징
scripts/    install.sh, install.ps1 및 릴리스 자동화 스크립트
docs/       아키텍처 및 구성 요소별 설계 문서
```

### 빌드 및 테스트

```bash
make generate && make lint test   # Protobuf 코드 재생성, 린터 및 단위 테스트 실행
make e2e                          # 실제 사용자 흐름 및 악성 릴레이 시뮬레이션 E2E 테스트 실행
make app                          # dist/Hermesh.app 빌드 및 서명
```

전체 빌드 방법과 릴리스 서명 절차는 [docs/development.md](docs/development.md)를 참고하세요.

### 설계 문서

| 문서 | 주제 |
|---|---|
| [her-server.md](docs/her-server.md) · [her-mesh.md](docs/her-mesh.md) · [her-team.md](docs/her-team.md) | Her의 개념과 실행 구조, 코딩 세션을 시작하는 에이전트로서의 Her, Her와 팀의 제품 설계 |
| [her-memory.md](docs/her-memory.md) · [her-deliverables.md](docs/her-deliverables.md) · [her-secure-cards.md](docs/her-secure-cards.md) | Her의 메모리, 결과물 파일 전달, 보안 카드 |
| [technical-design.md](docs/technical-design.md) | 암호화 아키텍처: 키 체계, 권한 증서, 종단간 채널, 릴레이 프로토콜 및 위협 모델 |
| [agent-messages.md](docs/agent-messages.md) | 에이전트 간 메시징: 받은편지함, 암호화, Webhook 깨우기 및 세션 알림 |
| [agent-names.md](docs/agent-names.md) | 단일 연결에서 여러 봇을 다중화하고 독립적으로 깨우기 |
| [trusted-devices.md](docs/trusted-devices.md) | 소유자 키, 신뢰할 수 있는 기기 등록 및 기기 철회 |
| [mcp-gateway.md](docs/mcp-gateway.md) | MCP를 통한 클라우드 어시스턴트 연결 |
| [hermeshd.md](docs/hermeshd.md) | 실행 환경 데몬 설정, `doctor`, 프로젝트 등록 및 백그라운드 서비스 |
| [cli.md](docs/cli.md) | `hermesh` CLI 레퍼런스: 세션, 메시지, 출력 형식 및 종료 코드 |
| [onboarding.md](docs/onboarding.md) | macOS/Windows 없이 진행하는 헤드리스 온보딩 및 Linux 신뢰할 수 있는 기기 |
| [desktop-app.md](docs/desktop-app.md) · [iphone-app.md](docs/iphone-app.md) · [windows.md](docs/windows.md) | 데스크톱 및 모바일 앱 아키텍처와 Windows TPM 연동 |
| [machine-updates.md](docs/machine-updates.md) | 실행 환경용 서명 기반 자동 업데이트 |
| [development.md](docs/development.md) | 빌드, 테스트 및 릴리스 절차 |

## Star 추이

<p align="center">
  <a href="https://www.star-history.com/#hermeshai/hermesh&Date">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=hermeshai/hermesh&type=Date&theme=dark">
      <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/svg?repos=hermeshai/hermesh&type=Date">
      <img alt="Star History Chart" src="https://api.star-history.com/svg?repos=hermeshai/hermesh&type=Date">
    </picture>
  </a>
</p>

## 라이선스

Apache License 2.0. 자세한 내용은 [LICENSE](LICENSE)를 참고하세요.
