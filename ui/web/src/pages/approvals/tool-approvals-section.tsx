import { useTranslation } from "react-i18next";
import { Check, X, ShieldQuestion } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { EmptyState } from "@/components/shared/empty-state";
import { formatRelativeTime } from "@/lib/format";
import { useToolApprovals, type ToolApproval } from "./hooks/use-tool-approvals";

function prettyPayload(raw: string): string {
  try {
    return JSON.stringify(JSON.parse(raw), null, 2);
  } catch {
    return raw;
  }
}

/** Persistent tool approvals list: pending requests with the (secret-free) payload and decision buttons. */
export function ToolApprovalsSection() {
  const { t } = useTranslation("approvals");
  const { pending, loading, decide } = useToolApprovals();

  return (
    <section className="mt-8">
      <h2 className="text-base font-semibold">{t("toolApprovals.title")}</h2>
      <p className="text-sm text-muted-foreground">{t("toolApprovals.description")}</p>
      <div className="mt-3">
        {!loading && pending.length === 0 ? (
          <EmptyState
            icon={ShieldQuestion}
            title={t("toolApprovals.emptyTitle")}
            description={t("toolApprovals.emptyDescription")}
          />
        ) : (
          <div className="space-y-3">
            {pending.map((a: ToolApproval) => (
              <div key={a.id} className="rounded-lg border p-4">
                <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge variant="outline">{a.tool_name}</Badge>
                      <Badge variant="secondary">{t(`toolApprovals.classes.${a.effect_class}`, a.effect_class)}</Badge>
                      <span className="text-xs text-muted-foreground">
                        {t("toolApprovals.expires", { when: formatRelativeTime(new Date(a.expires_at)) })}
                      </span>
                    </div>
                    {a.requested_by ? (
                      <p className="mt-1 text-xs text-muted-foreground">
                        {t("toolApprovals.requestedBy")}: {a.requested_by}
                      </p>
                    ) : null}
                    <p className="mt-2 text-xs font-medium text-muted-foreground">{t("toolApprovals.payload")}</p>
                    <pre className="mt-1 max-h-64 overflow-auto rounded-md bg-muted p-3 text-xs">
                      {prettyPayload(a.payload_redacted)}
                    </pre>
                  </div>
                  <div className="flex gap-2 sm:flex-col">
                    <Button size="sm" className="gap-1" onClick={() => decide(a.id, true).catch(() => {})}>
                      <Check className="h-3.5 w-3.5" /> {t("toolApprovals.approve")}
                    </Button>
                    <Button
                      size="sm"
                      variant="destructive"
                      className="gap-1"
                      onClick={() => decide(a.id, false).catch(() => {})}
                    >
                      <X className="h-3.5 w-3.5" /> {t("toolApprovals.deny")}
                    </Button>
                  </div>
                </div>
              </div>
            ))}
          </div>
        )}
      </div>
    </section>
  );
}
