import { useState, useEffect } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import type { AgentData } from "@/types/agent";

type ApprovalLevel = "full" | "edits" | "ask";

interface ApprovalConfig {
  level?: ApprovalLevel;
  approvers?: string[];
}

interface Props {
  agent: AgentData;
  onUpdate: (updates: Record<string, unknown>) => Promise<void>;
}

/** Pure helper (exported for tests): parse the comma-separated approvers input. */
export function parseApprovers(input: string): string[] {
  return [...new Set(input.split(",").map((s) => s.trim()).filter(Boolean))];
}

/** Owns other_config.approval ({level, approvers}). Level "full" (default) is stored as absent. */
export function ApprovalSettingsSection({ agent, onUpdate }: Props) {
  const { t } = useTranslation("agents");
  const otherConfig = (agent.other_config ?? {}) as Record<string, unknown>;
  const saved = (otherConfig.approval ?? {}) as ApprovalConfig;
  const savedLevel: ApprovalLevel = saved.level === "ask" || saved.level === "edits" ? saved.level : "full";
  const savedApprovers = (saved.approvers ?? []).join(", ");

  const [level, setLevel] = useState<ApprovalLevel>(savedLevel);
  const [approvers, setApprovers] = useState(savedApprovers);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    setLevel(savedLevel);
    setApprovers(savedApprovers);
  }, [savedLevel, savedApprovers]);

  const dirty = level !== savedLevel || approvers.trim() !== savedApprovers;

  const handleSave = async () => {
    setSaving(true);
    try {
      const bag = { ...otherConfig };
      const list = parseApprovers(approvers);
      if (level === "full" && list.length === 0) {
        delete bag.approval;
      } else {
        bag.approval = { ...(level !== "full" ? { level } : {}), ...(list.length ? { approvers: list } : {}) };
      }
      await onUpdate({ other_config: bag });
    } finally {
      setSaving(false);
    }
  };

  return (
    <section className="space-y-3 rounded-lg border p-3 sm:p-4">
      <div className="flex items-center justify-between">
        <div>
          <h3 className="text-sm font-medium">{t("detail.approval.title")}</h3>
          <p className="text-xs text-muted-foreground">{t("detail.approval.description")}</p>
        </div>
        {dirty && (
          <Button size="sm" onClick={handleSave} disabled={saving}>
            {saving ? t("saving", "Saving...") : t("save", "Save")}
          </Button>
        )}
      </div>
      <div className="space-y-2">
        <label className="text-sm font-medium">{t("detail.approval.level")}</label>
        <select
          value={level}
          onChange={(e) => setLevel(e.target.value as ApprovalLevel)}
          className="h-9 w-full rounded-md border bg-background px-3 text-base md:text-sm cursor-pointer"
        >
          <option value="full">{t("detail.approval.levelFull")}</option>
          <option value="edits">{t("detail.approval.levelEdits")}</option>
          <option value="ask">{t("detail.approval.levelAsk")}</option>
        </select>
        <p className="text-xs text-muted-foreground">{t("detail.approval.levelHint")}</p>
      </div>
      <div className="space-y-2">
        <label className="text-sm font-medium">{t("detail.approval.approvers")}</label>
        <Input
          value={approvers}
          onChange={(e) => setApprovers(e.target.value)}
          className="text-base md:text-sm"
        />
        <p className="text-xs text-muted-foreground">{t("detail.approval.approversHint")}</p>
      </div>
    </section>
  );
}
