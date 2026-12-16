import { useLayoutEffect, useMemo, useState } from "react";

import type { PageResp, PolicyView, ResourcePageQuery } from "@/api/types";
import type { PolicyScope } from "./commit";

const PAGE_SIZE = 100;
const MAX_QUERY_LENGTH = 128;

type Row = { id: string };
type FetchPage<T> = (params: ResourcePageQuery, signal: AbortSignal) => Promise<PageResp<T>>;
export type PageState<T> = { text: string } & (
  | { status: "loading" | "failed" | "tooLong"; data?: never }
  | { status: "ready"; data: PageResp<T> }
);

export function checkPolicyScope(data: PageResp<PolicyView>, scope: PolicyScope) {
  if (data.list.some(row => row.agent_id !== scope.agentID || row.datasource_id !== scope.datasourceID)) {
    throw new Error("Unexpected policy scope");
  }
  return data;
}

function validatePage<T extends Row>(data: PageResp<T>, page: number) {
  const expected = Math.max(0, Math.min(PAGE_SIZE, data.total - (page - 1) * PAGE_SIZE));
  if (!Number.isSafeInteger(data.total) || data.total < 0 ||
      data.page !== page || data.page_size !== PAGE_SIZE || !Array.isArray(data.list) ||
      data.list.length !== expected || data.list.some(row => typeof row.id !== "string" || !row.id.trim()) ||
      new Set(data.list.map(row => row.id)).size !== data.list.length) {
    throw new Error("Invalid resource page");
  }
}

// Each resource has its own request lifetime. A new search invalidates previous
// results immediately, even while waiting for the last keystroke.
export function createPager<T extends Row>(fetchPage: FetchPage<T>, publish: (state: PageState<T>) => void) {
  let controller: AbortController | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let text = "";
  let page = 1;

  function cancel() {
    controller?.abort();
    clearTimeout(timer);
  }

  async function read(signal: AbortSignal, q: string, requestedPage: number, recover: boolean): Promise<void> {
    try {
      const params = { page: requestedPage, page_size: PAGE_SIZE, ...(q ? { q } : {}) };
      const data = await fetchPage(params, signal);
      if (signal.aborted) return;
      validatePage(data, requestedPage);
      const last = Math.max(1, Math.ceil(data.total / PAGE_SIZE));
      if (requestedPage > last) {
        // A deletion may remove the last page. Correct once, never scan the list.
        if (!recover) throw new Error("Page moved again");
        page = last;
        return read(signal, q, last, false);
      }
      publish({ text, status: "ready", data });
    } catch {
      if (!signal.aborted) publish({ text, status: "failed" });
    }
  }

  function load(delay = 0) {
    cancel();
    const q = text.trim();
    if (Array.from(q).length > MAX_QUERY_LENGTH) {
      publish({ text, status: "tooLong" });
      return;
    }
    controller = new AbortController();
    const { signal } = controller;
    publish({ text, status: "loading" });
    if (delay) {
      timer = setTimeout(() => void read(signal, q, page, true), delay);
      return;
    }
    return read(signal, q, page, true);
  }

  return {
    cancel,
    refresh: () => load(),
    goTo(next: number) {
      if (!Number.isSafeInteger(next) || next < 1 || next === page) return;
      page = next;
      return load();
    },
    search(value: string, immediate = false) {
      text = value;
      page = 1;
      return load(!immediate && value.trim() ? 280 : 0);
    },
  };
}

export function useResourcePage<T extends Row>(fetchPage: FetchPage<T>, enabled = true) {
  const [state, setState] = useState<PageState<T>>({ text: "", status: "loading" });
  const pager = useMemo(() => createPager<T>(fetchPage, setState), [fetchPage]);
  useLayoutEffect(() => {
    if (enabled) void pager.refresh();
    return pager.cancel;
  }, [pager, enabled]);
  return { ...pager, state };
}

export type ResourcePage<T extends Row> = ReturnType<typeof useResourcePage<T>>;
