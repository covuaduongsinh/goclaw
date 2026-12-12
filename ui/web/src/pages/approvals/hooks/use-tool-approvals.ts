import { useState, useEffect, useCallback } from "react";
import { useWs } from "@/hooks/use-ws";
import { useAuthStore } from "@/stores/use-auth-store";
import { useWsEvent } from "@/hooks/use-ws-event";
import { Methods, Events } from "@/api/protocol";
import { toast } from "@/stores/use-toast-store";
import i18n from "@/i18n";

export interface ToolApproval {
  id: string;
  agent_id: string;
  session_key: string;
  tool_name: string;
  effect_class: string;
  payload_redacted: string;
  requested_by?: string;
  status: "pending" | "approved" | "denied" | "expired";
  expires_at: string;
  created_at: string;
}

/** Persistent tool approvals (tool.approval.*): survive restarts, decided by admins/approvers. */
export function useToolApprovals() {
  const ws = useWs();
  const connected = useAuthStore((s) => s.connected);
  const [pending, setPending] = useState<ToolApproval[]>([]);
  const [loading, setLoading] = useState(true);

  const load = useCallback(async () => {
    if (!connected) return;
    setLoading(true);
    try {
      const res = await ws.call<{ requests: ToolApproval[] }>(Methods.TOOL_APPROVAL_LIST, { status: "pending" });
      setPending(res.requests ?? []);
    } catch {
      setPending([]);
    } finally {
      setLoading(false);
    }
  }, [ws, connected]);

  useEffect(() => {
    load();
  }, [load]);
  useWsEvent(Events.TOOL_APPROVAL_REQUESTED, load);
  useWsEvent(Events.TOOL_APPROVAL_RESOLVED, load);

  const decide = useCallback(
    async (id: string, approve: boolean) => {
      try {
        await ws.call(approve ? Methods.TOOL_APPROVAL_APPROVE : Methods.TOOL_APPROVAL_DENY, { id });
        setPending((prev) => prev.filter((a) => a.id !== id));
        toast.success(i18n.t(approve ? "approvals:toolApprovals.approvedToast" : "approvals:toolApprovals.deniedToast"));
      } catch (err) {
        toast.error(i18n.t("approvals:toolApprovals.failedToast"), err instanceof Error ? err.message : "");
        throw err;
      }
    },
    [ws],
  );

  return { pending, loading, refresh: load, decide };
}
