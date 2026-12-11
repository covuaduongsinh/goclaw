import { useEffect, useMemo, useState } from "react";
import { Loader2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import {
  Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import type {
  DepartmentAssignment, DepartmentMember, DepartmentsMap,
} from "../hooks/use-departments";

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  member: DepartmentMember | null;
  currentDepartment: string;
  map: DepartmentsMap;
  onSave: (a: DepartmentAssignment) => Promise<void>;
}

const INPUT =
  "w-full rounded-md border bg-background px-3 py-2 text-base md:text-sm focus:outline-none focus:ring-2 focus:ring-ring";

/** Assign one agent to a department, optionally as Chief (+ extra departments in charge). */
export function DepartmentAssignDialog({ open, onOpenChange, member, currentDepartment, map, onSave }: Props) {
  const { t } = useTranslation("teams");
  const [department, setDepartment] = useState("");
  const [isChief, setIsChief] = useState(false);
  const [managed, setManaged] = useState("");
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (!open || !member) return;
    setDepartment(currentDepartment);
    setIsChief(member.isChief);
    setManaged((member.managedDepartments ?? []).join(", "));
  }, [open, member, currentDepartment]);

  const names = useMemo(() => map.departments.map((d) => d.name), [map.departments]);
  const targets = useMemo(
    () => (member ? map.edges.filter((e) => e.from === member.agentKey).map((e) => e.to) : []),
    [map.edges, member],
  );

  if (!member) return null;
  const trimmed = department.trim();
  const dirty =
    trimmed !== currentDepartment ||
    isChief !== member.isChief ||
    managed.trim() !== (member.managedDepartments ?? []).join(", ");

  const handleSave = async () => {
    setSaving(true);
    try {
      await onSave({
        agent: member.agentKey,
        department: trimmed,
        isChief: trimmed !== "" && isChief,
        managedDepartments:
          trimmed !== "" && isChief
            ? managed.split(",").map((s) => s.trim()).filter(Boolean)
            : [],
      });
      onOpenChange(false);
    } catch {
      // toast handled by hook
    } finally {
      setSaving(false);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>
            {member.emoji && <span className="mr-1">{member.emoji}</span>}
            {member.displayName || member.agentKey}
          </DialogTitle>
          <DialogDescription>{t("departments.assign.description")}</DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="space-y-1.5">
            <label className="text-sm font-medium" htmlFor="dept-name">{t("departments.assign.department")}</label>
            <input
              id="dept-name"
              list="dept-names"
              value={department}
              onChange={(e) => setDepartment(e.target.value)}
              placeholder={t("departments.assign.departmentPlaceholder")}
              className={INPUT}
            />
            <datalist id="dept-names">
              {names.map((n) => <option key={n} value={n} />)}
            </datalist>
            <p className="text-xs text-muted-foreground">{t("departments.assign.departmentHint")}</p>
          </div>

          <div className="flex items-center justify-between gap-3 rounded-lg border p-3">
            <div className="space-y-0.5">
              <div className="text-sm font-medium">{t("departments.assign.chief")}</div>
              <div className="text-xs text-muted-foreground">{t("departments.assign.chiefHint")}</div>
            </div>
            <Switch checked={isChief} onCheckedChange={setIsChief} disabled={trimmed === ""} />
          </div>

          {isChief && trimmed !== "" && (
            <div className="space-y-1.5">
              <label className="text-sm font-medium" htmlFor="dept-managed">{t("departments.assign.managed")}</label>
              <input
                id="dept-managed"
                value={managed}
                onChange={(e) => setManaged(e.target.value)}
                placeholder={t("departments.assign.managedPlaceholder")}
                className={INPUT}
              />
              <p className="text-xs text-muted-foreground">{t("departments.assign.managedHint")}</p>
            </div>
          )}

          {member.agentType === "open" && (
            <p className="rounded-md border border-amber-500/40 bg-amber-500/10 p-2 text-xs">
              {t("departments.assign.openWarning")}
            </p>
          )}

          <div className="space-y-1">
            <div className="text-xs font-medium text-muted-foreground">{t("departments.assign.canDelegateTo")}</div>
            <div className="text-sm">
              {targets.length > 0 ? targets.join(", ") : <span className="text-muted-foreground">{t("departments.assign.none")}</span>}
            </div>
          </div>

          <div className="flex justify-end gap-2 pt-2">
            <Button variant="outline" onClick={() => onOpenChange(false)} disabled={saving}>
              {t("create.cancel")}
            </Button>
            <Button onClick={handleSave} disabled={saving || !dirty}>
              {saving && <Loader2 className="mr-1.5 h-3.5 w-3.5 animate-spin" />}
              {t("links.save")}
            </Button>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
