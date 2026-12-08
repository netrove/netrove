import { keepPreviousData, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useState } from "react";
import { api, call, type Run, type RunState, type FailureClassName } from "../api/client";
import { useSession } from "./session";
import { useFail, useToast } from "../components/ui";

/** The refetch interval the user picked in the header. */
function useLive() {
  return useSession().refresh;
}

export function useDevices() {
  const refetchInterval = useLive();
  return useQuery({ queryKey: ["devices"], queryFn: () => call(api.GET("/devices")), refetchInterval });
}

export function useDevice(name: string) {
  const refetchInterval = useLive();
  return useQuery({
    queryKey: ["devices", name],
    queryFn: () => call(api.GET("/devices/{name}", { params: { path: { name } } })),
    refetchInterval,
  });
}

export function useBackupGroups() {
  const refetchInterval = useLive();
  return useQuery({ queryKey: ["backup-groups"], queryFn: () => call(api.GET("/backup-groups")), refetchInterval });
}

export function useOutputGroups() {
  return useQuery({ queryKey: ["output-groups"], queryFn: () => call(api.GET("/output-groups")) });
}

export function useAccessProfiles() {
  return useQuery({ queryKey: ["access-profiles"], queryFn: () => call(api.GET("/access-profiles")) });
}

export function useCredentials(enabled = true) {
  return useQuery({ queryKey: ["credentials"], queryFn: () => call(api.GET("/credentials")), enabled });
}

export function useScopes(enabled = true) {
  return useQuery({ queryKey: ["scopes"], queryFn: () => call(api.GET("/scopes")), enabled });
}

export function useTemplates() {
  return useQuery({ queryKey: ["templates"], queryFn: () => call(api.GET("/templates")), staleTime: 60_000 });
}

export function useTemplate(name: string, enabled = true) {
  return useQuery({
    queryKey: ["templates", name],
    queryFn: () => call(api.GET("/templates/{name}", { params: { path: { name } } })),
    enabled: enabled && name !== "",
  });
}

/** A value that follows `value` once it has stopped changing for `ms`. */
export function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = window.setTimeout(() => setV(value), ms);
    return () => window.clearTimeout(t);
  }, [value, ms]);
  return v;
}

/** Validates a template document on the server as it is being edited. */
export function useTemplateCheck(yaml: string) {
  const debounced = useDebounced(yaml, 450);
  return useQuery({
    queryKey: ["template-check", debounced],
    queryFn: () => call(api.POST("/template-check", { body: { yaml: debounced } })),
    enabled: debounced.trim() !== "",
    placeholderData: keepPreviousData,
    staleTime: Infinity,
    gcTime: 30_000,
  });
}

export function useCollectors() {
  const refetchInterval = useLive();
  return useQuery({ queryKey: ["collectors"], queryFn: () => call(api.GET("/collectors")), refetchInterval });
}

export function useFailureClasses() {
  return useQuery({
    queryKey: ["failure-classes"],
    queryFn: () => call(api.GET("/failure-classes")),
    staleTime: Infinity,
  });
}

export function useUsers(enabled = true) {
  return useQuery({ queryKey: ["users"], queryFn: () => call(api.GET("/users")), enabled });
}

export function useTokens() {
  return useQuery({ queryKey: ["tokens"], queryFn: () => call(api.GET("/tokens")) });
}

export function useVersion() {
  return useQuery({ queryKey: ["version"], queryFn: () => call(api.GET("/version")), staleTime: Infinity });
}

export type RunFilter = {
  device?: string;
  backupGroup?: string;
  state?: RunState;
  failureClass?: FailureClassName;
};

/** One page of runs, newest first. */
export function useRuns(f: RunFilter, limit = 100) {
  const refetchInterval = useLive();
  return useQuery({
    queryKey: ["runs", f, limit],
    queryFn: () => call(api.GET("/runs", { params: { query: { ...f, limit } } })),
    refetchInterval,
  });
}

/**
 * The runs queued within the last `minutes` minutes, following pages up to
 * a cap, for rate charts and failure analysis.
 */
export function useRecentRuns(f: RunFilter, minutes: number, maxPages = 5) {
  const refetchInterval = useLive();
  return useQuery({
    queryKey: ["runs", "recent", f, minutes],
    queryFn: async () => {
      const since = Date.now() - minutes * 60_000;
      const items: Run[] = [];
      let before: string | undefined;
      let truncated = false;
      for (let i = 0; i < maxPages; i++) {
        const page = await call(api.GET("/runs", { params: { query: { ...f, limit: 1000, before } } }));
        items.push(...page.items);
        const last = page.items[page.items.length - 1];
        if (!page.next || !last || Date.parse(last.queuedAt) < since) {
          truncated = false;
          break;
        }
        before = page.next;
        truncated = i === maxPages - 1;
      }
      return { items: items.filter((r) => Date.parse(r.finishedAt ?? r.queuedAt) >= since), truncated };
    },
    refetchInterval,
  });
}

export function useRun(id: string, live: boolean) {
  const refresh = useLive();
  return useQuery({
    queryKey: ["runs", "one", id],
    queryFn: () => call(api.GET("/runs/{id}", { params: { path: { id } } })),
    // A running backup is followed every second, whatever the page setting.
    refetchInterval: live ? 1000 : refresh,
  });
}

export function useDeviceVersions(name: string) {
  const refetchInterval = useLive();
  return useQuery({
    queryKey: ["versions", name],
    queryFn: () => call(api.GET("/devices/{name}/versions", { params: { path: { name }, query: { limit: 200 } } })),
    refetchInterval,
  });
}

export function useDiff(name: string, from: number, to: number) {
  return useQuery({
    queryKey: ["diff", name, from, to],
    queryFn: () => call(api.GET("/devices/{name}/diff", { params: { path: { name }, query: { from, to } } })),
    enabled: from !== to,
  });
}

/**
 * Runs an API action: tracks busy state, shows a toast with the matching
 * CLI command, reports errors (to onError when given, else in a toast) and
 * refreshes every query afterwards.
 */
export function useAction() {
  const qc = useQueryClient();
  const toast = useToast();
  const fail = useFail();
  const [busy, setBusy] = useState(false);
  const run = useCallback(
    async <T,>(fn: () => Promise<T>, done?: string | ((v: T) => string), cli?: string, onError?: (e: unknown) => void): Promise<T | undefined> => {
      setBusy(true);
      try {
        const v = await fn();
        if (done) toast(typeof done === "function" ? done(v) : done, { cli });
        await qc.invalidateQueries();
        // Actions without a response body (204) resolve to true.
        return v === undefined ? (true as T) : v;
      } catch (e) {
        if (onError) onError(e);
        else fail(e);
        return undefined;
      } finally {
        setBusy(false);
      }
    },
    [qc, toast, fail],
  );
  return { run, busy };
}
