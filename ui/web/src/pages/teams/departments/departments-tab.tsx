import { useState } from "react";
import { Crown, Loader2, Pencil, RefreshCw, SlidersHorizontal } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useMinLoading } from "@/hooks/use-min-loading";
import {
  useDepartments, type DepartmentMember,
} from "../hooks/use-departments";
import { DepartmentAssignDialog } from "./department-assign-dialog";
import { DepartmentPolicyDialog } from "./department-policy-dialog";

function MemberRow({ m, onEdit }: { m: DepartmentMember; onEdit: (m: DepartmentMember) => void }) {
  const { t } = useTranslation("teams");
  return (
    <li className="flex items-center gap-2 py-1.5">
      <span className="flex min-w-0 flex-1 items-center gap-1.5 text-sm">
        {m.isChief && <Crown className="h-3.5 w-3.5 shrink-0 text-amber-500" aria-label={t("departments.chief")} />}
        {m.emoji && <span>{m.emoji}</span>}
        <span className="truncate">{m.displayName || m.agentKey}</span>
        {m.agentType === "open" && <Badge variant="outline" className="text-2xs">open</Badge>}
      </span>
      <Button variant="ghost" size="icon" className="h-7 w-7" onClick={() => onEdit(m)} aria-label={t("departments.edit")}>
        <Pencil className="h-3.5 w-3.5" />
      </Button>
    </li>
  );
}

/** Department map: cards per department (Chief crown), policy dialog, per-agent assignment. */
export function DepartmentsTab() {
  const { t } = useTranslation("teams");
  const { data, loading, refresh, assign, setPolicy } = useDepartments();
  const spinning = useMinLoading(loading);
  const [policyOpen, setPolicyOpen] = useState(false);
  const [editing, setEditing] = useState<{ member: DepartmentMember; department: string } | null>(null);

  if (!data) {
    return (
      <div className="flex justify-center py-12 text-muted-foreground">
        <Loader2 className="h-5 w-5 animate-spin" />
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="space-y-0.5">
          <h3 className="text-base font-semibold">{t("departments.title")}</h3>
          <p className="text-xs text-muted-foreground">
            {t("departments.summary", { reach: t(`departments.policy.${data.policy.reach}`), count: data.edgeCount })}
          </p>
        </div>
        <div className="flex gap-2">
          <Button variant="outline" size="sm" onClick={refresh} disabled={spinning}>
            <RefreshCw className={"h-3.5 w-3.5" + (spinning ? " animate-spin" : "")} />
          </Button>
          <Button size="sm" className="gap-1.5" onClick={() => setPolicyOpen(true)}>
            <SlidersHorizontal className="h-3.5 w-3.5" />
            {t("departments.coordination")}
          </Button>
        </div>
      </div>

      {data.departments.length === 0 && (
        <p className="rounded-lg border border-dashed p-6 text-center text-sm text-muted-foreground">
          {t("departments.empty")}
        </p>
      )}

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-3">
        {data.departments.map((d) => (
          <section key={d.name} className="rounded-lg border p-4">
            <header className="mb-2 flex items-center justify-between">
              <h4 className="text-sm font-semibold">{d.name}</h4>
              <Badge variant="secondary" className="text-2xs">{d.members.length}</Badge>
            </header>
            <ul className="divide-y">
              {d.members.map((m) => (
                <MemberRow key={m.agentId} m={m} onEdit={(member) => setEditing({ member, department: d.name })} />
              ))}
            </ul>
          </section>
        ))}

        {data.unassigned.length > 0 && (
          <section className="rounded-lg border border-dashed p-4">
            <header className="mb-1">
              <h4 className="text-sm font-semibold">{t("departments.unassigned")}</h4>
              <p className="text-xs text-muted-foreground">{t("departments.unassignedHint")}</p>
            </header>
            <ul className="divide-y">
              {data.unassigned.map((m) => (
                <MemberRow key={m.agentId} m={m} onEdit={(member) => setEditing({ member, department: "" })} />
              ))}
            </ul>
          </section>
        )}
      </div>

      <DepartmentPolicyDialog
        open={policyOpen}
        onOpenChange={setPolicyOpen}
        reach={data.policy.reach}
        onSave={setPolicy}
      />
      <DepartmentAssignDialog
        open={editing !== null}
        onOpenChange={(o) => { if (!o) setEditing(null); }}
        member={editing?.member ?? null}
        currentDepartment={editing?.department ?? ""}
        map={data}
        onSave={(a) => assign([a])}
      />
    </div>
  );
}
