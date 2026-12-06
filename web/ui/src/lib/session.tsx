import { createContext, useContext } from "react";
import type { User } from "../api/client";

export type SessionCtx = {
  user: User;
  /** Polling interval in ms; false when the user refreshes manually. */
  refresh: number | false;
  logout: () => void;
};

export const Session = createContext<SessionCtx | null>(null);

export function useSession(): SessionCtx {
  const s = useContext(Session);
  if (!s) throw new Error("useSession outside a session");
  return s;
}

/** Operators and admins may run backups and manage devices. */
export function canOperate(u: User): boolean {
  return u.role === "operator" || u.role === "admin";
}

export function isAdmin(u: User): boolean {
  return u.role === "admin";
}
