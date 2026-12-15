import { createContext, useContext, useMemo, useRef, type ReactNode, type RefObject } from "react";
import { pendingApproval } from "@hermesh/her-client";
import type { Conversation } from "./her/connection";
import type { SendOp } from "./her/Approval";
import { officeEdits, type OfficeEdit, type OfficeSelection } from "./officeAgent";

type OfficeChat = {
  session: string | null;
  op: SendOp;
  live: boolean;
  approval: boolean;
  available: boolean;
  edits: OfficeEdit[];
  selection: RefObject<OfficeSelection | null>;
  reveal: RefObject<((key: string) => void) | null>;
  quote: (text: string) => void;
};
export const OfficeChatContext = createContext<OfficeChat | null>(null);
export const OfficeClose = createContext<(() => void) | undefined>(undefined);
export const OfficeJump = createContext<OfficeEdit | undefined>(undefined);

export function useOfficeChat(session: string) {
  const chat = useContext(OfficeChatContext);
  return chat?.session === session ? chat : null;
}

export function OfficeChatProvider({ conv, op, quote, children }: { conv: Conversation; op: SendOp; quote: OfficeChat["quote"]; children: ReactNode }) {
  const selection = useRef<OfficeSelection | null>(null);
  const reveal = useRef<((key: string) => void) | null>(null);
  const edits = useMemo(() => conv.view ? officeEdits(conv.view) : [], [conv.view]);
  return <OfficeChatContext.Provider value={{
    session: conv.session, op, live: !!conv.view?.live, approval: !!conv.view && !!pendingApproval(conv.view),
    available: !!conv.rpc && !!conv.view && !conv.noModel, edits, selection, reveal, quote,
  }}>{children}</OfficeChatContext.Provider>;
}
