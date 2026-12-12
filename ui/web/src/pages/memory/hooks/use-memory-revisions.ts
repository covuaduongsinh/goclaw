import { useCallback } from "react";
import { useInfiniteQuery, useQueryClient } from "@tanstack/react-query";
import { useHttp } from "@/hooks/use-ws";
import { queryKeys } from "@/lib/query-keys";
import { toast } from "@/stores/use-toast-store";
import i18next from "i18next";
import type { MemoryRevision } from "@/types/memory";

const REVISIONS_KEY = "memory-revisions";

const PAGE_SIZE = 50;

/** List the memory change journal for an agent (newest first), paged by a created_at cursor. */
export function useMemoryRevisions(agentId: string) {
  const http = useHttp();

  const q = useInfiniteQuery({
    queryKey: [REVISIONS_KEY, agentId],
    initialPageParam: "",
    queryFn: async ({ pageParam }) => {
      const params: Record<string, string> = { limit: String(PAGE_SIZE) };
      if (pageParam) params.before = pageParam;
      const res = await http.get<{ revisions: MemoryRevision[] }>(`/v1/agents/${agentId}/memory/revisions`, params);
      return res.revisions;
    },
    getNextPageParam: (last) => (last.length >= PAGE_SIZE ? last[last.length - 1]?.created_at : undefined),
    staleTime: 15_000,
    enabled: !!agentId,
  });

  const revisions = q.data?.pages.flat() ?? [];
  return { revisions, loading: q.isLoading, hasMore: !!q.hasNextPage, loadingMore: q.isFetchingNextPage, loadMore: q.fetchNextPage };
}

/** Fetch one revision including before/after content (for the diff view). */
export function useMemoryRevisionActions(agentId: string) {
  const http = useHttp();
  const queryClient = useQueryClient();

  const getRevision = useCallback(
    (id: string) => http.get<MemoryRevision>(`/v1/agents/${agentId}/memory/revisions/${id}`),
    [http, agentId],
  );

  const undo = useCallback(
    async (id: string) => {
      try {
        await http.post(`/v1/agents/${agentId}/memory/revisions/${id}/undo`, {});
        toast.success(i18next.t("memory:history.undone"));
        await Promise.all([
          queryClient.invalidateQueries({ queryKey: [REVISIONS_KEY, agentId] }),
          queryClient.invalidateQueries({ queryKey: queryKeys.memory.all }),
        ]);
        return true;
      } catch (err) {
        toast.error(i18next.t("memory:history.undoFailed"), err instanceof Error ? err.message : "");
        return false;
      }
    },
    [http, agentId, queryClient],
  );

  return { getRevision, undo };
}
