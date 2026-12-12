import { useState } from "react";
import { useTranslation } from "react-i18next";
import { History, Eye, Undo2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ConfirmDialog } from "@/components/shared/confirm-dialog";
import { formatRelativeTime } from "@/lib/format";
import { useMemoryRevisions, useMemoryRevisionActions } from "../hooks/use-memory-revisions";
import { RevisionDetailDialog } from "./revision-detail-dialog";
import type { MemoryRevision } from "@/types/memory";

interface Props {
  agentId: string;
}

export function HistoryTab({ agentId }: Props) {
  const { t } = useTranslation("memory");
  const { revisions, loading, hasMore, loadingMore, loadMore } = useMemoryRevisions(agentId);
  const { getRevision, undo } = useMemoryRevisionActions(agentId);
  const [viewId, setViewId] = useState<string | null>(null);
  const [undoTarget, setUndoTarget] = useState<MemoryRevision | null>(null);
  const [undoing, setUndoing] = useState(false);

  if (!agentId) {
    return <p className="text-xs text-muted-foreground py-8 text-center">{t("history.selectAgent")}</p>;
  }
  if (loading && revisions.length === 0) {
    return <div className="h-[200px] animate-pulse rounded-md bg-muted" />;
  }
  if (revisions.length === 0) {
    return (
      <div className="flex flex-col items-center justify-center py-12 text-center space-y-2">
        <History className="h-8 w-8 text-muted-foreground/40" />
        <p className="text-sm font-medium">{t("history.empty")}</p>
        <p className="text-xs text-muted-foreground">{t("history.emptyHint")}</p>
      </div>
    );
  }

  const confirmUndo = async () => {
    if (!undoTarget) return;
    setUndoing(true);
    try {
      if (await undo(undoTarget.id)) setUndoTarget(null);
    } finally {
      setUndoing(false);
    }
  };

  return (
    <div className="space-y-3">
      <div className="overflow-x-auto rounded-md border">
        <table className="w-full min-w-[600px] text-sm">
          <thead className="bg-muted/50 text-xs text-muted-foreground">
            <tr>
              <th className="px-3 py-2 text-left font-medium">{t("history.time")}</th>
              <th className="px-3 py-2 text-left font-medium">{t("history.file")}</th>
              <th className="px-3 py-2 text-left font-medium">{t("history.change")}</th>
              <th className="px-3 py-2 text-left font-medium">{t("history.by")}</th>
              <th className="px-3 py-2 text-left font-medium">{t("history.scope")}</th>
              <th className="px-3 py-2" />
            </tr>
          </thead>
          <tbody>
            {revisions.map((r) => (
              <tr key={r.id} className="border-t hover:bg-muted/30">
                <td className="px-3 py-2 whitespace-nowrap text-xs text-muted-foreground">
                  {formatRelativeTime(r.created_at)}
                </td>
                <td className="px-3 py-2 font-mono text-xs break-all">{r.path}</td>
                <td className="px-3 py-2">
                  <Badge variant="outline">{t(`history.op.${r.op}`)}</Badge>
                </td>
                <td className="px-3 py-2 text-xs">
                  {t(`history.actor.${r.actor}`)}
                  {r.actor_ref ? <span className="text-muted-foreground"> · {r.actor_ref}</span> : null}
                </td>
                <td className="px-3 py-2 text-xs">{r.user_id || t("history.shared")}</td>
                <td className="px-3 py-2">
                  <div className="flex justify-end gap-1">
                    <Button variant="ghost" size="sm" className="gap-1" onClick={() => setViewId(r.id)}>
                      <Eye className="h-3.5 w-3.5" /> {t("history.view")}
                    </Button>
                    {r.op !== "archive" && (
                      <Button variant="ghost" size="sm" className="gap-1" onClick={() => setUndoTarget(r)}>
                      <Undo2 className="h-3.5 w-3.5" /> {t("history.undo")}
                    </Button>
                    )}
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {hasMore && (
        <div className="flex justify-center">
          <Button variant="outline" size="sm" disabled={loadingMore} onClick={() => loadMore()}>
            {t("history.loadMore")}
          </Button>
        </div>
      )}

      <RevisionDetailDialog revisionId={viewId} onClose={() => setViewId(null)} getRevision={getRevision} />

      <ConfirmDialog
        open={!!undoTarget}
        onOpenChange={(o) => !o && setUndoTarget(null)}
        title={t("history.undoTitle")}
        description={t("history.undoDesc")}
        confirmLabel={t("history.undoConfirm")}
        variant="destructive"
        onConfirm={confirmUndo}
        loading={undoing}
      />
    </div>
  );
}
