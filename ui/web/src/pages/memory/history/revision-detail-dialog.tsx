import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { toast } from "@/stores/use-toast-store";
import type { MemoryRevision } from "@/types/memory";

interface Props {
  revisionId: string | null;
  onClose: () => void;
  getRevision: (id: string) => Promise<MemoryRevision>;
}

export function RevisionDetailDialog({ revisionId, onClose, getRevision }: Props) {
  const { t } = useTranslation("memory");
  const [rev, setRev] = useState<MemoryRevision | null>(null);
  // Keep latest callbacks in refs so inline props do not retrigger the fetch effect.
  const onCloseRef = useRef(onClose);
  const getRef = useRef(getRevision);
  onCloseRef.current = onClose;
  getRef.current = getRevision;

  useEffect(() => {
    if (!revisionId) {
      setRev(null);
      return;
    }
    let cancelled = false;
    getRef.current(revisionId)
      .then((r) => !cancelled && setRev(r))
      .catch(() => {
        if (!cancelled) {
          toast.error(t("history.loadFailed"));
          onCloseRef.current();
        }
      });
    return () => {
      cancelled = true;
    };
  }, [revisionId, t]);

  const side = (label: string, exists: boolean, content: string | undefined, emptyLabel: string) => (
    <div className="min-w-0 space-y-1">
      <p className="text-xs font-medium text-muted-foreground">{label}</p>
      <pre className="max-h-[50dvh] overflow-auto whitespace-pre-wrap break-words rounded-md border bg-muted/30 p-2 text-xs">
        {exists ? content || "" : emptyLabel}
      </pre>
    </div>
  );

  return (
    <Dialog open={!!revisionId} onOpenChange={(o) => !o && onClose()}>
      <DialogContent className="sm:max-w-4xl">
        <DialogHeader>
          <DialogTitle>{t("history.detailTitle")}</DialogTitle>
          {rev && <p className="font-mono text-xs text-muted-foreground break-all">{rev.path}</p>}
        </DialogHeader>
        {rev ? (
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            {side(t("history.before"), !!rev.before_hash, rev.before_content, t("history.notExist"))}
            {side(t("history.after"), !!rev.after_hash, rev.after_content, t("history.removed"))}
          </div>
        ) : (
          <div className="h-[120px] animate-pulse rounded-md bg-muted" />
        )}
      </DialogContent>
    </Dialog>
  );
}
