import { useEffect, useState } from "react";
import { Loader2 } from "lucide-react";
import { useTranslation } from "react-i18next";
import {
  Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import type { DepartmentReach } from "../hooks/use-departments";

const OPTIONS: DepartmentReach[] = ["open", "chiefs", "closed"];

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  reach: DepartmentReach;
  onSave: (reach: DepartmentReach) => Promise<void>;
}

/** Three-way policy for cross-department delegation (mirrors MausBot's dialog). */
export function DepartmentPolicyDialog({ open, onOpenChange, reach, onSave }: Props) {
  const { t } = useTranslation("teams");
  const [value, setValue] = useState<DepartmentReach>(reach);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (open) setValue(reach);
  }, [open, reach]);

  const handleSave = async () => {
    setSaving(true);
    try {
      await onSave(value);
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
          <DialogTitle>{t("departments.policy.title")}</DialogTitle>
          <DialogDescription>{t("departments.policy.description")}</DialogDescription>
        </DialogHeader>
        <RadioGroup value={value} onValueChange={(v) => setValue(v as DepartmentReach)}>
          {OPTIONS.map((o) => (
            <label
              key={o}
              htmlFor={`reach-${o}`}
              className="flex cursor-pointer items-start gap-3 rounded-lg border p-3 hover:bg-muted/40"
            >
              <RadioGroupItem id={`reach-${o}`} value={o} className="mt-0.5" />
              <span className="space-y-0.5">
                <span className="block text-sm font-medium">{t(`departments.policy.${o}`)}</span>
                <span className="block text-xs text-muted-foreground">{t(`departments.policy.${o}Hint`)}</span>
              </span>
            </label>
          ))}
        </RadioGroup>
        <div className="flex justify-end gap-2 pt-2">
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={saving}>
            {t("create.cancel")}
          </Button>
          <Button onClick={handleSave} disabled={saving || value === reach}>
            {saving && <Loader2 className="mr-1.5 h-3.5 w-3.5 animate-spin" />}
            {t("links.save")}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
