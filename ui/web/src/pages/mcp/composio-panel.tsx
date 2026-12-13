import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { CheckCircle2, ChevronDown, ChevronRight, ExternalLink, KeyRound, Link2, RefreshCw, Search, Trash2, Unplug } from "lucide-react";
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

interface ToolkitCard {
  slug: string;
  name: string;
  description: string;
  logo?: string;
  categories?: string[];
  noAuth?: boolean;
}

export function ComposioPanel() {
  const { t } = useTranslation("mcp");
  const http = useHttp();

  const [settings, setSettings] = useState<ComposioSettings | null>(null);
  const [apiKey, setApiKey] = useState("");
  const [enabled, setEnabled] = useState(false);
  const [enabledToolkits, setEnabledToolkits] = useState<string[]>([]);
  const [authConfigsText, setAuthConfigsText] = useState("");
  const [showAdvanced, setShowAdvanced] = useState(false);

  const [catalog, setCatalog] = useState<ToolkitCard[]>([]);
  const [searchQuery, setSearchQuery] = useState("");
  const [accounts, setAccounts] = useState<ComposioAccount[]>([]);
  const [shared, setShared] = useState<ComposioAccount[]>([]);
  const [sharedToolkit, setSharedToolkit] = useState("gmail");
  const [sharedName, setSharedName] = useState("team");

  const [saving, setSaving] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [connectingSlug, setConnectingSlug] = useState<string | null>(null);
  const [signInSessionId, setSignInSessionId] = useState<string | null>(null);
  const [signInUrl, setSignInUrl] = useState<string | null>(null);
  const pollTimerRef = useRef<number | null>(null);

  const parseAuthConfigs = (text: string): Record<string, string> => {
    const out: Record<string, string> = {};
    for (const line of text.split("\n")) {
      const idx = line.indexOf("=");
      if (idx > 0) {
        const k = line.slice(0, idx).trim().toLowerCase();
        const v = line.slice(idx + 1).trim();
        if (k && v) out[k] = v;
      }
    }
    return out;
  };

  const loadAll = useCallback(async () => {
    try {
      const cfg = await http.get<ComposioSettings>("/v1/composio/settings");
      setSettings(cfg);
      setEnabled(cfg.enabled);
      setEnabledToolkits(cfg.enabledToolkits ?? []);
      setAuthConfigsText(
        Object.entries(cfg.authConfigs ?? {})
          .map(([k, v]) => `${k}=${v}`)
          .join("\n"),
      );
      if ((cfg.enabledToolkits ?? []).length > 0) {
        setSharedToolkit((prev) => prev || cfg.enabledToolkits[0] || "gmail");
      }
    } catch {
      // Non-admin users won't access settings; keep null.
    }
    try {
      const [catRes, mineRes] = await Promise.all([
        http.get<{ toolkits: ToolkitCard[] }>("/v1/composio/catalog"),
        http.get<{ accounts: ComposioAccount[] }>("/v1/composio/accounts"),
      ]);
      setCatalog(catRes.toolkits ?? []);
      setAccounts(mineRes.accounts ?? []);
    } catch {
      // ignore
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
    const onMessage = (ev: MessageEvent) => {
      if (ev.data?.type === "composio-connected") {
        toast.success(t("composio.connectedSuccess", { app: ev.data.toolkit || "" }));
        void loadAll();
      }
    };
    window.addEventListener("message", onMessage);
    return () => {
      window.removeEventListener("message", onMessage);
      if (pollTimerRef.current) window.clearInterval(pollTimerRef.current);
    };
  }, [loadAll, t]);

  const persistSettings = async (nextEnabled: boolean, nextToolkits: string[], nextAuthText: string, nextApiKey = "") => {
    setSaving(true);
    try {
      await http.put("/v1/composio/settings", {
        apiKey: nextApiKey.trim(),
        enabled: nextEnabled,
        enabledToolkits: nextToolkits,
        authConfigs: parseAuthConfigs(nextAuthText),
      });
      if (nextApiKey.trim()) setApiKey("");
      toast.success(t("composio.saved"));
      await loadAll();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed");
    } finally {
      setSaving(false);
    }
  };

  const handleToggleEnabled = async (val: boolean) => {
    setEnabled(val);
    await persistSettings(val, enabledToolkits, authConfigsText);
  };

  const handleToggleToolkit = async (slug: string) => {
    const lower = slug.toLowerCase();
    const next = enabledToolkits.includes(lower)
      ? enabledToolkits.filter((s) => s !== lower)
      : [...enabledToolkits, lower];
    setEnabledToolkits(next);
    await persistSettings(enabled, next, authConfigsText);
  };

  const handleStartSignIn = async () => {
    try {
      const res = await http.post<{ sessionId: string; url: string }>("/v1/composio/signin/start", {});
      setSignInSessionId(res.sessionId);
      setSignInUrl(res.url);
      if (res.url) window.open(res.url, "_blank", "noopener");

      if (pollTimerRef.current) window.clearInterval(pollTimerRef.current);
      pollTimerRef.current = window.setInterval(async () => {
        try {
          const poll = await http.get<{ status: string; linked: boolean }>(
            `/v1/composio/signin/poll?id=${encodeURIComponent(res.sessionId)}`,
          );
          if (poll.linked) {
            if (pollTimerRef.current) window.clearInterval(pollTimerRef.current);
            pollTimerRef.current = null;
            setSignInSessionId(null);
            setSignInUrl(null);
            toast.success(t("composio.signInLinked"));
            await loadAll();
          } else if (poll.status === "expired" || poll.status === "refused") {
            if (pollTimerRef.current) window.clearInterval(pollTimerRef.current);
            pollTimerRef.current = null;
            setSignInSessionId(null);
            setSignInUrl(null);
          }
        } catch {
          // keep polling briefly
        }
      }, 3000);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed");
    }
  };

  const handleRefreshAccounts = async () => {
    setRefreshing(true);
    try {
      const res = await http.post<{ accounts: ComposioAccount[] }>("/v1/composio/accounts/refresh", {});
      setAccounts(res.accounts ?? []);
      toast.success(t("composio.refreshed"));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed");
    } finally {
      setRefreshing(false);
    }
  };

  const handleConnectMine = async (slug: string) => {
    setConnectingSlug(slug);
    try {
      const res = await http.post<{ redirectUrl: string }>("/v1/composio/connect", { toolkit: slug });
      if (res.redirectUrl) window.open(res.redirectUrl, "_blank", "noopener");
      await loadAll();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed");
    } finally {
      setConnectingSlug(null);
    }
  };

  const handleDisconnectMine = async (slug: string) => {
    try {
      await http.delete(`/v1/composio/accounts?toolkit=${encodeURIComponent(slug)}`);
      toast.success(t("composio.disconnected"));
      await loadAll();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed");
    }
  };

  const handleConnectShared = async () => {
    if (!sharedToolkit.trim() || !sharedName.trim()) return;
    try {
      const res = await http.post<{ redirectUrl: string }>("/v1/composio/accounts/shared", {
        name: sharedName.trim(),
        toolkit: sharedToolkit.trim().toLowerCase(),
      });
      if (res.redirectUrl) window.open(res.redirectUrl, "_blank", "noopener");
      await loadAll();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed");
    }
  };

  const handleDeleteShared = async (userId: string, toolkit: string) => {
    try {
      await http.delete(`/v1/composio/accounts/shared?userId=${encodeURIComponent(userId)}&toolkit=${encodeURIComponent(toolkit)}`);
      await loadAll();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed");
    }
  };

  const handleDiscoverAuthConfigs = async () => {
    try {
      const res = await http.get<{ authConfigs: Record<string, string> }>("/v1/composio/auth-configs");
      const merged = { ...parseAuthConfigs(authConfigsText), ...(res.authConfigs ?? {}) };
      const text = Object.entries(merged)
        .map(([k, v]) => `${k}=${v}`)
        .join("\n");
      setAuthConfigsText(text);
      toast.success(t("composio.authConfigsSynced", { count: Object.keys(res.authConfigs ?? {}).length }));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "Failed");
    }
  };

  const accountBySlug = useMemo(() => {
    const m = new Map<string, ComposioAccount>();
    for (const a of accounts) {
      m.set(a.toolkit.toLowerCase(), a);
    }
    return m;
  }, [accounts]);

  const filteredCatalog = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    const list = catalog.filter(
      (c) =>
        !q ||
        c.slug.includes(q) ||
        c.name.toLowerCase().includes(q) ||
        c.description.toLowerCase().includes(q),
    );
    // Prioritize connected & enabled apps at the top.
    return [...list].sort((a, b) => {
      const aConn = accountBySlug.get(a.slug)?.status === "connected" ? 2 : enabledToolkits.includes(a.slug) ? 1 : 0;
      const bConn = accountBySlug.get(b.slug)?.status === "connected" ? 2 : enabledToolkits.includes(b.slug) ? 1 : 0;
      if (aConn !== bConn) return bConn - aConn;
      return a.name.localeCompare(b.name);
    });
  }, [catalog, searchQuery, accountBySlug, enabledToolkits]);

  return (
    <div className="mt-8 space-y-6 rounded-lg border bg-card p-4 sm:p-6">
      <div className="flex flex-wrap items-center justify-between gap-3 border-b pb-4">
        <div>
          <div className="flex items-center gap-2">
            <h3 className="text-base font-semibold">{t("composio.title")}</h3>
            {settings?.hasApiKey ? (
              <Badge variant="success" className="gap-1">
                <CheckCircle2 className="h-3 w-3" />
                {t("composio.keyLinked")}
              </Badge>
            ) : (
              <Badge variant="secondary">{t("composio.keyNotLinked")}</Badge>
            )}
          </div>
          <p className="text-sm text-muted-foreground">{t("composio.description")}</p>
        </div>
        {settings && (
          <div className="flex items-center gap-2">
            <Label htmlFor="composio-enabled" className="text-sm">
              {t("composio.enabled")}
            </Label>
            <Switch id="composio-enabled" checked={enabled} onCheckedChange={handleToggleEnabled} />
          </div>
        )}
      </div>

      {/* Admin: Browser OAuth Sign-In or API Key */}
      {settings && (
        <div className="space-y-4 border-b pb-5">
          <div className="flex flex-wrap items-end gap-3">
            <Button onClick={handleStartSignIn} variant={settings.hasApiKey ? "outline" : "default"} size="sm" className="gap-1.5">
              <ExternalLink className="h-4 w-4" />
              {t("composio.signInBrowser")}
            </Button>

            {signInSessionId && signInUrl && (
              <span className="text-xs text-muted-foreground flex items-center gap-1.5">
                <RefreshCw className="h-3.5 w-3.5 animate-spin" />
                {t("composio.waitingSignIn")}
                <a href={signInUrl} target="_blank" rel="noreferrer" className="underline text-primary">
                  {t("composio.reopenLink")}
                </a>
              </span>
            )}

            <div className="flex flex-1 min-w-[240px] items-end gap-2">
              <div className="flex-1 space-y-1">
                <Label className="text-xs text-muted-foreground flex items-center gap-1">
                  <KeyRound className="h-3 w-3" />
                  {t("composio.orApiKey")}
                </Label>
                <Input
                  type="password"
                  value={apiKey}
                  onChange={(e) => setApiKey(e.target.value)}
                  placeholder={settings.hasApiKey ? t("composio.apiKeySet") : "ak_... / uak_..."}
                  className="text-base md:text-sm"
                />
              </div>
              <Button
                onClick={() => persistSettings(enabled, enabledToolkits, authConfigsText, apiKey)}
                disabled={saving || !apiKey.trim()}
                size="sm"
                variant="secondary"
              >
                {t("composio.saveKey")}
              </Button>
            </div>
          </div>
        </div>
      )}

      {/* Searchable App Catalog + 1-click OAuth Connect */}
      <div className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h4 className="text-sm font-semibold">{t("composio.appsCatalog")}</h4>
            <p className="text-xs text-muted-foreground">{t("composio.appsCatalogHint")}</p>
          </div>
          <div className="flex items-center gap-2">
            <div className="relative w-56">
              <Search className="absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
              <Input
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
                placeholder={t("composio.searchApps")}
                className="pl-8 text-base md:text-sm"
              />
            </div>
            <Button variant="outline" size="sm" onClick={handleRefreshAccounts} disabled={refreshing}>
              <RefreshCw className={`h-4 w-4 mr-1 ${refreshing ? "animate-spin" : ""}`} />
              {t("composio.refresh")}
            </Button>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {filteredCatalog.slice(0, 36).map((app) => {
            const acct = accountBySlug.get(app.slug);
            const isConnected = acct?.status === "connected";
            const isPending = acct?.status === "pending";
            const isEnabled = enabledToolkits.includes(app.slug);

            return (
              <div
                key={app.slug}
                className={`flex flex-col justify-between rounded-lg border p-3.5 transition-colors ${
                  isEnabled ? "border-primary/40 bg-primary/5" : "bg-background/60"
                }`}
              >
                <div className="space-y-2">
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex items-center gap-2.5 min-w-0">
                      {app.logo ? (
                        <img src={app.logo} alt={app.name} className="h-7 w-7 rounded object-contain shrink-0 bg-white p-0.5" />
                      ) : (
                        <div className="h-7 w-7 rounded bg-muted flex items-center justify-center text-xs font-semibold uppercase shrink-0">
                          {app.name.slice(0, 2)}
                        </div>
                      )}
                      <div className="min-w-0">
                        <div className="font-medium text-sm truncate">{app.name}</div>
                        <div className="font-mono text-[11px] text-muted-foreground truncate">{app.slug}</div>
                      </div>
                    </div>
                    {settings && (
                      <Switch
                        checked={isEnabled}
                        onCheckedChange={() => handleToggleToolkit(app.slug)}
                        aria-label={`Enable ${app.name}`}
                      />
                    )}
                  </div>
                  <p className="text-xs text-muted-foreground line-clamp-2">{app.description}</p>
                </div>

                <div className="mt-3 pt-2.5 border-t flex items-center justify-between gap-2">
                  {isConnected ? (
                    <Badge variant="success">{t("composio.statusConnected")}</Badge>
                  ) : isPending ? (
                    <Badge variant="secondary">{t("composio.statusPending")}</Badge>
                  ) : app.noAuth ? (
                    <Badge variant="outline">{t("composio.noAuth")}</Badge>
                  ) : (
                    <span className="text-xs text-muted-foreground">{t("composio.statusNotConnected")}</span>
                  )}

                  {!app.noAuth && (
                    <div className="flex items-center gap-1">
                      <Button
                        size="sm"
                        variant={isConnected ? "outline" : "default"}
                        className="h-7 px-2.5 text-xs gap-1"
                        disabled={connectingSlug === app.slug || !enabled}
                        onClick={() => handleConnectMine(app.slug)}
                      >
                        <Link2 className="h-3 w-3" />
                        {isConnected ? t("composio.reconnect") : t("composio.connectBtn")}
                      </Button>
                      {acct && (
                        <Button
                          size="sm"
                          variant="ghost"
                          className="h-7 w-7 p-0 text-destructive"
                          onClick={() => handleDisconnectMine(app.slug)}
                          title={t("composio.disconnect")}
                        >
                          <Unplug className="h-3.5 w-3.5" />
                        </Button>
                      )}
                    </div>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      </div>

      {/* Shared Accounts (Admin) */}
      {settings && (
        <div className="space-y-3 border-t pt-4">
          <div>
            <h4 className="text-sm font-semibold">{t("composio.sharedAccounts")}</h4>
            <p className="text-xs text-muted-foreground">{t("composio.sharedAccountsHint")}</p>
          </div>
          <div className="flex flex-col gap-2 sm:flex-row">
            <select
              value={sharedToolkit}
              onChange={(e) => setSharedToolkit(e.target.value)}
              className="h-9 rounded-md border bg-background px-3 text-base md:text-sm"
            >
              {(enabledToolkits.length > 0 ? enabledToolkits : catalog.slice(0, 12).map((c) => c.slug)).map((slug) => (
                <option key={slug} value={slug}>
                  {slug}
                </option>
              ))}
            </select>
            <Input
              value={sharedName}
              onChange={(e) => setSharedName(e.target.value)}
              placeholder={t("composio.sharedName")}
              className="text-base md:text-sm sm:max-w-xs"
            />
            <Button onClick={handleConnectShared} size="sm" variant="outline" disabled={!enabled}>
              {t("composio.connectShared")}
            </Button>
          </div>
          {shared.length > 0 && (
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              {shared.map((a) => (
                <div key={a.id} className="flex items-center justify-between rounded border px-3 py-2 text-sm">
                  <span>
                    {a.userId} <span className="font-mono text-xs text-muted-foreground">({a.toolkit})</span>
                  </span>
                  <div className="flex items-center gap-2">
                    <Badge variant={a.status === "connected" ? "success" : "secondary"}>{a.status}</Badge>
                    <Button variant="ghost" size="icon" className="h-7 w-7" onClick={() => handleDeleteShared(a.userId, a.toolkit)}>
                      <Trash2 className="h-3.5 w-3.5 text-destructive" />
                    </Button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {/* Advanced: Custom Auth Config IDs (collapsible, optional) */}
      {settings && (
        <div className="border-t pt-3">
          <button
            type="button"
            className="flex items-center gap-1.5 text-xs font-medium text-muted-foreground hover:text-foreground"
            onClick={() => setShowAdvanced((v) => !v)}
          >
            {showAdvanced ? <ChevronDown className="h-3.5 w-3.5" /> : <ChevronRight className="h-3.5 w-3.5" />}
            {t("composio.advancedTitle")}
          </button>
          {showAdvanced && (
            <div className="mt-3 space-y-2">
              <div className="flex items-center justify-between">
                <Label className="text-xs text-muted-foreground">{t("composio.authConfigs")}</Label>
                <Button type="button" variant="outline" size="sm" className="h-7 text-xs" onClick={handleDiscoverAuthConfigs}>
                  {t("composio.discoverAuthConfigs")}
                </Button>
              </div>
              <Textarea
                rows={3}
                value={authConfigsText}
                onChange={(e) => setAuthConfigsText(e.target.value)}
                placeholder="xero=ac_..."
                className="font-mono text-base md:text-sm"
              />
              <Button onClick={() => persistSettings(enabled, enabledToolkits, authConfigsText)} disabled={saving} size="sm">
                {t("composio.save")}
              </Button>
            </div>
          )}
        </div>
      )}
    </div>
  );
}
