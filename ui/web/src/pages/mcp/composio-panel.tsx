import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { useHttp } from "@/hooks/use-ws";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import { Badge } from "@/components/ui/badge";
import { toast } from "@/stores/use-toast-store";

interface ComposioSettings {
  hasApiKey: boolean;
  enabled: boolean;
  enabledToolkits: string[];
  authConfigs: Record<string, string>;
}

interface ComposioAccount {
  id: string;
  userId: string;
  toolkit: string;
  status: string;
}

export function ComposioPanel() {
  const { t } = useTranslation("mcp");
  const http = useHttp();
  const [settings, setSettings] = useState<ComposioSettings | null>(null);
  const [apiKey, setApiKey] = useState("");
  const [enabled, setEnabled] = useState(false);
  const [toolkitsText, setToolkitsText] = useState("");
  const [authConfigsText, setAuthConfigsText] = useState("");
  const [accounts, setAccounts] = useState<ComposioAccount[]>([]);
  const [shared, setShared] = useState<ComposioAccount[]>([]);
  const [connectToolkit, setConnectToolkit] = useState("");
  const [sharedName, setSharedName] = useState("");
  const [saving, setSaving] = useState(false);

  const loadAll = useCallback(async () => {
    try {
      const cfg = await http.get<ComposioSettings>("/v1/composio/settings");
      setSettings(cfg);
      setEnabled(cfg.enabled);
      setToolkitsText((cfg.enabledToolkits ?? []).join(", "));
      setAuthConfigsText(
        Object.entries(cfg.authConfigs ?? {})
          .map(([k, v]) => `${k}=${v}`)
          .join("\n"),
      );
    } catch {
      // Non-admin users won't access settings; keep null.
    }
    try {
      const mine = await http.get<{ accounts: ComposioAccount[] }>("/v1/composio/accounts");
      setAccounts(mine.accounts ?? []);
    } catch {
      setAccounts([]);
    }
    try {
      const sh = await http.get<{ accounts: ComposioAccount[] }>("/v1/composio/accounts/shared");
      setShared(sh.accounts ?? []);
    } catch {
      setShared([]);
    }
  }, [http]);

  useEffect(() => {
    loadAll();
  }, [loadAll]);

  const handleSave = async () => {
    setSaving(true);
    try {
      const enabledToolkits = toolkitsText
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean);
      const authConfigs: Record<string, string> = {};
      for (const line of authConfigsText.split("\n")) {
        const idx = line.indexOf("=");
        if (idx > 0) {
          const k = line.slice(0, idx).trim();
          const v = line.slice(idx + 1).trim();
          if (k && v) authConfigs[k] = v;
        }
      }
      await http.put("/v1/composio/settings", {
        apiKey: apiKey.trim(),
        enabled,
        enabledToolkits,
        authConfigs,
      });
      setApiKey("");
      toast.success(t("composio.saved"));
      await loadAll();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed");
    } finally {
      setSaving(false);
    }
  };

  const handleConnectMine = async () => {
    if (!connectToolkit.trim()) return;
    try {
      const res = await http.post<{ redirectUrl: string }>("/v1/composio/connect", {
        toolkit: connectToolkit.trim(),
      });
      if (res.redirectUrl) window.open(res.redirectUrl, "_blank", "noopener");
      await loadAll();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed");
    }
  };

  const handleConnectShared = async () => {
    if (!connectToolkit.trim() || !sharedName.trim()) return;
    try {
      const res = await http.post<{ redirectUrl: string }>("/v1/composio/accounts/shared", {
        name: sharedName.trim(),
        toolkit: connectToolkit.trim(),
      });
      if (res.redirectUrl) window.open(res.redirectUrl, "_blank", "noopener");
      await loadAll();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed");
    }
  };

  return (
    <div className="mt-8 space-y-6 rounded-lg border bg-card p-4 sm:p-6">
      <div>
        <h3 className="text-base font-semibold">{t("composio.title")}</h3>
        <p className="text-sm text-muted-foreground">{t("composio.description")}</p>
      </div>

      {settings && (
        <div className="space-y-4 border-b pb-5">
          <div className="flex items-center justify-between">
            <Label>{t("composio.enabled")}</Label>
            <Switch checked={enabled} onCheckedChange={setEnabled} />
          </div>
          <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Label>{t("composio.apiKey")}</Label>
              <Input
                type="password"
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
                placeholder={settings.hasApiKey ? t("composio.apiKeySet") : "ck_..."}
                className="text-base md:text-sm"
              />
            </div>
            <div className="space-y-1.5">
              <Label>{t("composio.toolkits")}</Label>
              <Input
                value={toolkitsText}
                onChange={(e) => setToolkitsText(e.target.value)}
                placeholder="gmail, googlesheets, googledrive"
                className="text-base md:text-sm"
              />
            </div>
          </div>
          <div className="space-y-1.5">
            <Label>{t("composio.authConfigs")}</Label>
            <Textarea
              rows={3}
              value={authConfigsText}
              onChange={(e) => setAuthConfigsText(e.target.value)}
              placeholder="gmail=ac_..."
              className="font-mono text-base md:text-sm"
            />
          </div>
          <Button onClick={handleSave} disabled={saving} size="sm">
            {t("composio.save")}
          </Button>
        </div>
      )}

      <div className="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <div className="space-y-3">
          <h4 className="text-sm font-semibold">{t("composio.connectedApps")}</h4>
          <div className="flex gap-2">
            <Input
              value={connectToolkit}
              onChange={(e) => setConnectToolkit(e.target.value)}
              placeholder={t("composio.connectToolkit")}
              className="text-base md:text-sm"
            />
            <Button onClick={handleConnectMine} size="sm" variant="outline">
              {t("composio.connectBtn")}
            </Button>
          </div>
          {accounts.length === 0 ? (
            <p className="text-xs text-muted-foreground">{t("composio.noAccounts")}</p>
          ) : (
            <div className="space-y-1.5">
              {accounts.map((a) => (
                <div key={a.id} className="flex items-center justify-between rounded border px-3 py-1.5 text-sm">
                  <span>{a.toolkit}</span>
                  <Badge variant={a.status === "connected" ? "success" : "secondary"}>{a.status}</Badge>
                </div>
              ))}
            </div>
          )}
        </div>

        {settings && (
          <div className="space-y-3">
            <h4 className="text-sm font-semibold">{t("composio.sharedAccounts")}</h4>
            <div className="flex flex-col gap-2 sm:flex-row">
              <Input
                value={sharedName}
                onChange={(e) => setSharedName(e.target.value)}
                placeholder={t("composio.sharedName")}
                className="text-base md:text-sm"
              />
              <Button onClick={handleConnectShared} size="sm" variant="outline">
                {t("composio.connectShared")}
              </Button>
            </div>
            {shared.length === 0 ? (
              <p className="text-xs text-muted-foreground">{t("composio.noAccounts")}</p>
            ) : (
              <div className="space-y-1.5">
                {shared.map((a) => (
                  <div key={a.id} className="flex items-center justify-between rounded border px-3 py-1.5 text-sm">
                    <span>
                      {a.userId} ({a.toolkit})
                    </span>
                    <Badge variant={a.status === "connected" ? "success" : "secondary"}>{a.status}</Badge>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  );
}
