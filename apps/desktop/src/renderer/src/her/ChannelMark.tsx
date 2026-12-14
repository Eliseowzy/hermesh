import type { Session } from "@hermesh/proto/session";
import { AgentLogo } from "@hermesh/ui";
import feishu from "../../../../../ios/Hermesh/Assets.xcassets/Channels/feishu.imageset/feishu.svg";
import telegram from "../../../../../ios/Hermesh/Assets.xcassets/Channels/telegram.imageset/telegram.svg";
import weixin from "../../../../../ios/Hermesh/Assets.xcassets/Channels/weixin.imageset/weixin.svg";
import type { ChannelKind } from "./channels";

// A chat channel's mark: its app's icon, the same picture the iPhone and Android apps show, from the iOS asset
// catalog (sources in ChannelMark in apps/ios/Hermesh/Views/Her/HerChannels.swift). It stands for Her's avatar on a
// channel place's conversation in the session list. Lark wears Feishu's: they are one app.

const icons: Record<ChannelKind, string> = { feishu, lark: feishu, telegram, weixin };

/** A channel's mark: its app's icon on a rounded square. */
export function ChannelMark({ kind, size = 26 }: { kind: string; size?: number }) {
  const icon = icons[kind as ChannelKind];
  const style = { width: size, height: size, borderRadius: Math.round(size * 0.27) };
  if (!icon) return <span className="ch-mark" style={style} aria-hidden="true" />;
  return <img className="ch-mark" data-kind={kind} src={icon} style={style} alt="" aria-hidden="true" draggable={false} />;
}

/** A session's logo: its channel's mark for a conversation in a chat place, else its agent's. */
export function SessionLogo({ s, size }: { s: Session; size: number }) {
  return s.herSource ? <ChannelMark kind={s.herSource.channel} size={size} /> : <AgentLogo agent={s.agent} size={size} />;
}
