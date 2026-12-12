import { useForm, Controller } from "react-hook-form";
import { zodResolver } from "@hookform/resolvers/zod";
import { useTranslation } from "react-i18next";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import type { CronCommandSpec, CronPrecheckConfig, CronSchedule } from "./hooks/use-cron";
import { slugify } from "@/lib/slug";
import { useAgents } from "@/pages/agents/hooks/use-agents";
import { cronCreateSchema, type CronCreateFormData } from "@/schemas/cron.schema";

interface CronFormDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSubmit: (data: {
    name: string;
    schedule: CronSchedule;
    message?: string;
    command?: CronCommandSpec;
    agentId?: string;
    maxRunDurationSeconds?: number;
    maxDailyRuns?: number;
    precheckConfig?: CronPrecheckConfig;
  }) => Promise<void>;
}

export function CronFormDialog({ open, onOpenChange, onSubmit }: CronFormDialogProps) {
  const { t } = useTranslation("cron");
  const { agents } = useAgents();

  const { register, control, handleSubmit, watch, setValue, reset, formState: { errors, isSubmitting } } = useForm<CronCreateFormData>({
    resolver: zodResolver(cronCreateSchema),
    mode: "onChange",
    defaultValues: {
      name: "",
      payloadKind: "agent_turn",
      message: "",
      commandArgvText: "sh\n-c\necho hello",
      commandCwd: "",
      commandTimeoutSeconds: "",
      commandNoOutputTimeoutSeconds: "",
      commandOutputMaxBytes: "",
      commandInput: "",
      agentId: "",
      scheduleKind: "every",
      everyValue: "60",
      cronExpr: "0 * * * *",
      maxRunDurationSeconds: "10800",
      maxDailyRuns: "24",
      precheckType: "none",
      precheckUrl: "",
      precheckJsonPath: "",
      precheckMcpServer: "",
      precheckMcpTool: "",
    },
  });

  const scheduleKind = watch("scheduleKind");
  const payloadKind = watch("payloadKind");
  const precheckType = watch("precheckType");

  const onFormSubmit = async (data: CronCreateFormData) => {
    let schedule: CronSchedule;
    if (data.scheduleKind === "every") {
      schedule = { kind: "every", everyMs: Number(data.everyValue) * 1000 };
    } else if (data.scheduleKind === "cron") {
      schedule = { kind: "cron", expr: data.cronExpr };
    } else {
      schedule = { kind: "at", atMs: Date.now() + 60000 };
    }

    const command = data.payloadKind === "command"
      ? {
        argv: (data.commandArgvText || "").split("\n").map((v) => v.trim()).filter(Boolean),
        cwd: data.commandCwd?.trim() || undefined,
        timeoutSeconds: data.commandTimeoutSeconds ? Number(data.commandTimeoutSeconds) : undefined,
        noOutputTimeoutSeconds: data.commandNoOutputTimeoutSeconds ? Number(data.commandNoOutputTimeoutSeconds) : undefined,
        outputMaxBytes: data.commandOutputMaxBytes ? Number(data.commandOutputMaxBytes) : undefined,
        input: data.commandInput || undefined,
      } satisfies CronCommandSpec
      : undefined;

    const precheckConfig: CronPrecheckConfig | undefined =
      data.precheckType === "http_json"
        ? { type: "http_json", url: data.precheckUrl?.trim(), jsonPath: data.precheckJsonPath?.trim() }
        : data.precheckType === "mcp_readonly_tool"
          ? { type: "mcp_readonly_tool", mcpServer: data.precheckMcpServer?.trim(), mcpTool: data.precheckMcpTool?.trim(), jsonPath: data.precheckJsonPath?.trim() }
          : undefined;

    await onSubmit({
      name: data.name,
      schedule,
      message: data.payloadKind === "agent_turn" ? data.message : undefined,
      command,
      agentId: data.agentId || undefined,
      maxRunDurationSeconds: data.maxRunDurationSeconds ? Number(data.maxRunDurationSeconds) : undefined,
      maxDailyRuns: data.maxDailyRuns ? Number(data.maxDailyRuns) : undefined,
      precheckConfig,
    });
    onOpenChange(false);
    reset();
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] flex flex-col">
        <DialogHeader>
          <DialogTitle>{t("create.title")}</DialogTitle>
        </DialogHeader>
        <div className="space-y-4 -mx-4 px-4 sm:-mx-6 sm:px-6 overflow-y-auto min-h-0">
          <div className="space-y-2">
            <Label>{t("create.name")}</Label>
            <Input
              {...register("name")}
              onChange={(e) => setValue("name", slugify(e.target.value), { shouldValidate: true })}
              placeholder={t("create.namePlaceholder")}
            />
            {errors.name ? (
              <p className="text-xs text-destructive">{errors.name.message}</p>
            ) : (
              <p className="text-xs text-muted-foreground">{t("create.nameHint")}</p>
            )}
          </div>

          <div className="space-y-2">
            <Label>{t("create.agentId")}</Label>
            <Controller
              control={control}
              name="agentId"
              render={({ field }) => (
                <Select
                  value={field.value || "__default__"}
                  onValueChange={(v) => field.onChange(v === "__default__" ? "" : v)}
                >
                  <SelectTrigger className="text-base md:text-sm">
                    <SelectValue placeholder={t("create.agentIdPlaceholder")} />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="__default__">{t("create.agentIdPlaceholder")}</SelectItem>
                    {agents.map((a) => (
                      <SelectItem key={a.id} value={a.id}>
                        {a.display_name || a.agent_key || a.id}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              )}
            />
          </div>


          <div className="space-y-2">
            <Label>{t("create.payloadType")}</Label>
            <div className="flex gap-2">
              {(["agent_turn", "command"] as const).map((kind) => (
                <Button
                  key={kind}
                  type="button"
                  variant={payloadKind === kind ? "default" : "outline"}
                  size="sm"
                  onClick={() => setValue("payloadKind", kind, { shouldValidate: true })}
                >
                  {kind === "command" ? t("payload.command") : t("payload.agent")}
                </Button>
              ))}
            </div>
          </div>

          <div className="space-y-2">
            <Label>{t("create.scheduleType")}</Label>
            <div className="flex gap-2">
              {(["every", "cron", "at"] as const).map((kind) => (
                <Button
                  key={kind}
                  variant={scheduleKind === kind ? "default" : "outline"}
                  size="sm"
                  onClick={() => setValue("scheduleKind", kind)}
                >
                  {kind === "every" ? t("create.every") : kind === "cron" ? t("create.cron") : t("create.once")}
                </Button>
              ))}
            </div>
          </div>

          {scheduleKind === "every" && (
            <div className="space-y-2">
              <Label>{t("create.intervalSeconds")}</Label>
              <Input
                type="number"
                min={1}
                {...register("everyValue")}
                placeholder="60"
              />
            </div>
          )}

          {scheduleKind === "cron" && (
            <div className="space-y-2">
              <Label>{t("create.cronExpression")}</Label>
              <Input
                {...register("cronExpr")}
                placeholder="0 * * * *"
              />
              <p className="text-xs text-muted-foreground">{t("create.cronHint")}</p>
            </div>
          )}

          {scheduleKind === "at" && (
            <p className="text-sm text-muted-foreground">
              {t("create.onceDesc")}
            </p>
          )}

          {payloadKind === "agent_turn" ? (
            <div className="space-y-2">
              <Label>{t("create.message")}</Label>
              <Textarea
                {...register("message")}
                placeholder={t("create.messagePlaceholder")}
                rows={3}
              />
              {errors.message && (
                <p className="text-xs text-destructive">{errors.message.message}</p>
              )}
            </div>
          ) : (
            <div className="space-y-3 rounded-md border p-3">
              <div className="space-y-2">
                <Label>{t("detail.commandArgv")}</Label>
                <Textarea {...register("commandArgvText")} rows={4} className="font-mono text-base md:text-sm" />
                {errors.commandArgvText ? (
                  <p className="text-xs text-destructive">{errors.commandArgvText.message}</p>
                ) : (
                  <p className="text-xs text-muted-foreground">{t("detail.commandArgvHelp")}</p>
                )}
              </div>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div className="space-y-2">
                  <Label>{t("detail.commandCwd")}</Label>
                  <Input {...register("commandCwd")} placeholder={t("detail.defaultWorkingDirectory")} />
                </div>
                <div className="space-y-2">
                  <Label>{t("detail.commandTimeout")}</Label>
                  <Input type="number" min={0} {...register("commandTimeoutSeconds")} placeholder={t("detail.defaultValue")} />
                  {errors.commandTimeoutSeconds && <p className="text-xs text-destructive">{errors.commandTimeoutSeconds.message}</p>}
                </div>
                <div className="space-y-2">
                  <Label>{t("detail.commandNoOutputTimeout")}</Label>
                  <Input type="number" min={0} {...register("commandNoOutputTimeoutSeconds")} placeholder={t("detail.none")} />
                  {errors.commandNoOutputTimeoutSeconds && <p className="text-xs text-destructive">{errors.commandNoOutputTimeoutSeconds.message}</p>}
                </div>
                <div className="space-y-2">
                  <Label>{t("detail.commandOutputLimit")}</Label>
                  <Input type="number" min={0} {...register("commandOutputMaxBytes")} placeholder={t("detail.defaultValue")} />
                  {errors.commandOutputMaxBytes && <p className="text-xs text-destructive">{errors.commandOutputMaxBytes.message}</p>}
                </div>
              </div>
              <div className="space-y-2">
                <Label>{t("detail.commandInput")}</Label>
                <Textarea {...register("commandInput")} rows={3} className="font-mono text-base md:text-sm" placeholder={t("detail.none")} />
              </div>
            </div>
          )}
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <div className="space-y-2">
              <Label>{t("limits.maxRunDurationSeconds")}</Label>
              <Input type="number" min={60} {...register("maxRunDurationSeconds")} className="text-base md:text-sm" />
            </div>
            <div className="space-y-2">
              <Label>{t("limits.maxDailyRuns")}</Label>
              <Input type="number" min={1} {...register("maxDailyRuns")} className="text-base md:text-sm" />
            </div>
          </div>
          <div className="space-y-2">
            <Label>{t("limits.precheckType")}</Label>
            <Controller
              name="precheckType"
              control={control}
              render={({ field }) => (
                <Select value={field.value || "none"} onValueChange={field.onChange}>
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="none">{t("limits.precheckNone")}</SelectItem>
                    <SelectItem value="http_json">{t("limits.precheckHttpJson")}</SelectItem>
                    <SelectItem value="mcp_readonly_tool">{t("limits.precheckMcpTool")}</SelectItem>
                  </SelectContent>
                </Select>
              )}
            />
          </div>
          {precheckType === "http_json" && (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-2">
                <Label>{t("limits.precheckUrl")}</Label>
                <Input {...register("precheckUrl")} placeholder="https://..." className="text-base md:text-sm" />
              </div>
              <div className="space-y-2">
                <Label>{t("limits.precheckJsonPath")}</Label>
                <Input {...register("precheckJsonPath")} placeholder="$.data.latest_id" className="text-base md:text-sm" />
              </div>
            </div>
          )}
          {precheckType === "mcp_readonly_tool" && (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <div className="space-y-2">
                <Label>{t("limits.precheckMcpServer")}</Label>
                <Input {...register("precheckMcpServer")} className="text-base md:text-sm" />
              </div>
              <div className="space-y-2">
                <Label>{t("limits.precheckMcpToolName")}</Label>
                <Input {...register("precheckMcpTool")} className="text-base md:text-sm" />
              </div>
              <div className="space-y-2">
                <Label>{t("limits.precheckJsonPath")}</Label>
                <Input {...register("precheckJsonPath")} placeholder="$.items" className="text-base md:text-sm" />
              </div>
            </div>
          )}
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)} disabled={isSubmitting}>
            {t("create.cancel")}
          </Button>
          <Button
            onClick={handleSubmit(onFormSubmit)}
            disabled={isSubmitting || !!errors.name || (payloadKind === "agent_turn" ? !!errors.message : !!errors.commandArgvText)}
          >
            {isSubmitting ? t("create.creating") : t("create.create")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
