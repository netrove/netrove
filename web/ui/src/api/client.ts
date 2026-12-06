import createClient from "openapi-fetch";
import type { components, paths } from "./schema";

export type S = components["schemas"];
export type Device = S["Device"];
export type Run = S["Run"];
export type RunState = S["RunState"];
export type FailureClassName = S["FailureClassName"];
export type User = S["User"];
export type Role = S["Role"];

// The session cookie authenticates the UI. State-changing requests must
// carry X-Netrove-Request, which other sites cannot set (CSRF defense).
export const api = createClient<paths>({
  baseUrl: "/api/v1",
  credentials: "same-origin",
  headers: { "X-Netrove-Request": "ui" },
});

/** An RFC 9457 problem returned by the API. */
export class ApiError extends Error {
  status: number;
  title: string;
  detail?: string;
  errors?: { field?: string; message?: string }[];
  constructor(status: number, body: unknown) {
    const p = (body ?? {}) as { title?: string; detail?: string; errors?: { field?: string; message?: string }[] };
    super(p.detail || p.title || `HTTP ${status}`);
    this.status = status;
    this.title = p.title || `HTTP ${status}`;
    this.detail = p.detail;
    this.errors = p.errors;
  }
}

let onUnauthorized: () => void = () => {};
/** Registers what to do when the session has expired (show the login page). */
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn;
}

/** Unwraps an openapi-fetch result, throwing ApiError on failure. */
export async function call<T>(p: Promise<{ data?: T; error?: unknown; response: Response }>): Promise<T> {
  const { data, error, response } = await p;
  if (!response.ok) {
    if (response.status === 401) onUnauthorized();
    throw new ApiError(response.status, error);
  }
  return data as T;
}

/** Formats any error for display. */
export function errorText(e: unknown): string {
  if (e instanceof ApiError) {
    const fields = e.errors?.map((x) => (x.field ? `${x.field}: ${x.message}` : x.message)).filter(Boolean);
    return [e.detail || e.title, ...(fields ?? [])].join(" · ");
  }
  return e instanceof Error ? e.message : String(e);
}
