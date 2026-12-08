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

/**
 * Credentials and access profiles are personal (metadata.owner is the
 * owner's username) or shared (no owner, managed by admins). Only the
 * owner changes a personal one; its owner or an admin may delete it.
 */
export function mayChange(u: User, owner: string | undefined): boolean {
  return owner ? owner === u.username : isAdmin(u);
}

export function mayDelete(u: User, owner: string | undefined): boolean {
  return mayChange(u, owner) || isAdmin(u);
}

/** Whether a credential may be listed in an access profile with this owner. */
export function sameOwner(a: string | undefined, b: string | undefined): boolean {
  return (a ?? "") === (b ?? "");
}
