import { createContext } from "react";

/** In a side chat: takes one of its messages back to the main conversation, to be sent with the next message there. Null everywhere else. */
export const BringBack = createContext<((m: { itemId: string; own: boolean; text: string }) => void) | null>(null);
