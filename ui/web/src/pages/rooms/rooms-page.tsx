import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { AlertTriangle, Plus, RefreshCw, Trash2, Users } from "lucide-react";
import { useHttp } from "@/hooks/use-ws";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import { Badge } from "@/components/ui/badge";
import { toast } from "@/stores/use-toast-store";

interface ChatRoomMember {
  id?: string;
  roomId?: string;
  channelInstanceId: string;
  agentId: string;
  roleDescription: string;
  botUsername?: string;
}

interface ChatRoom {
  id: string;
  platform: string;
  chatId: string;
  topicId?: string;
  mode: "fixed" | "auto";
  fallbackAgent?: string;
  maxResponders: number;
  silentIfNone: boolean;
  members?: ChatRoomMember[];
}

interface RoomDecision {
  id: string;
  platform: string;
  chatId: string;
  messageKey: string;
  decidedAgents: string[];
  probs: Record<string, number>;
  latencyMs: number;
  createdAt: string;
}

interface ListRoomsResponse {
  rooms: ChatRoom[];
  telegramPrivacyWarnings: string[];
}

interface ListDecisionsResponse {
  decisions: RoomDecision[];
}

const emptyMember = (): ChatRoomMember => ({
  channelInstanceId: "",
  agentId: "",
  roleDescription: "",
  botUsername: "",
});

export function RoomsPage() {
  const { t } = useTranslation("channels");
  const http = useHttp();

  const [rooms, setRooms] = useState<ChatRoom[]>([]);
  const [privacyWarnings, setPrivacyWarnings] = useState<string[]>([]);
  const [decisions, setDecisions] = useState<RoomDecision[]>([]);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);

  // Form state
  const [editingId, setEditingId] = useState<string>("");
  const [platform, setPlatform] = useState("telegram");
  const [chatId, setChatId] = useState("");
  const [topicId, setTopicId] = useState("");
  const [mode, setMode] = useState<"fixed" | "auto">("auto");
  const [fallbackAgent, setFallbackAgent] = useState("");
  const [maxResponders, setMaxResponders] = useState("1");
  const [silentIfNone, setSilentIfNone] = useState(false);
  const [members, setMembers] = useState<ChatRoomMember[]>([emptyMember()]);

  const loadAll = useCallback(async () => {
    setLoading(true);
    try {
      const [roomsRes, decRes] = await Promise.all([
        http.get<ListRoomsResponse>("/v1/rooms"),
        http.get<ListDecisionsResponse>("/v1/rooms/decisions?limit=50"),
      ]);
      setRooms(roomsRes.rooms ?? []);
      setPrivacyWarnings(roomsRes.telegramPrivacyWarnings ?? []);
      setDecisions(decRes.decisions ?? []);
    } catch (err) {
      toast.error(t("rooms.loadError"), err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, [http, t]);

  useEffect(() => {
    loadAll();
  }, [loadAll]);

  const resetForm = () => {
    setEditingId("");
    setPlatform("telegram");
    setChatId("");
    setTopicId("");
    setMode("auto");
    setFallbackAgent("");
    setMaxResponders("1");
    setSilentIfNone(false);
    setMembers([emptyMember()]);
  };

  const editRoom = (room: ChatRoom) => {
    setEditingId(room.id);
    setPlatform(room.platform);
    setChatId(room.chatId);
    setTopicId(room.topicId ?? "");
    setMode(room.mode);
    setFallbackAgent(room.fallbackAgent ?? "");
    setMaxResponders(String(room.maxResponders || 1));
    setSilentIfNone(room.silentIfNone);
    setMembers(room.members && room.members.length > 0 ? room.members : [emptyMember()]);
  };

  const handleSave = async () => {
    if (!chatId.trim()) {
      toast.error(t("rooms.chatIdRequired"));
      return;
    }
    setSaving(true);
    try {
      const cleanMembers = members
        .filter((m) => m.agentId.trim() && m.channelInstanceId.trim())
        .map((m) => ({
          channelInstanceId: m.channelInstanceId.trim(),
          agentId: m.agentId.trim(),
          roleDescription: m.roleDescription.trim(),
          botUsername: m.botUsername?.trim() || undefined,
        }));
      await http.post("/v1/rooms", {
        id: editingId || undefined,
        platform: platform.trim(),
        chatId: chatId.trim(),
        topicId: topicId.trim(),
        mode,
        fallbackAgent: fallbackAgent.trim(),
        maxResponders: Math.max(1, parseInt(maxResponders, 10) || 1),
        silentIfNone,
        members: cleanMembers,
      });
      toast.success(t("rooms.saved"));
      resetForm();
      await loadAll();
    } catch (err) {
      toast.error(t("rooms.saveError"), err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  };

  const handleDelete = async (id: string) => {
    try {
      await http.delete(`/v1/rooms/${id}`);
      toast.success(t("rooms.deleted"));
      if (editingId === id) {
        resetForm();
      }
      await loadAll();
    } catch (err) {
      toast.error(t("rooms.deleteError"), err instanceof Error ? err.message : String(err));
    }
  };

  return (
    <div className="p-4 md:p-6 space-y-6 max-w-6xl mx-auto">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold flex items-center gap-2">
            <Users className="h-5 w-5" />
            {t("rooms.title")}
          </h1>
          <p className="text-sm text-muted-foreground">{t("rooms.description")}</p>
        </div>
        <Button variant="outline" size="sm" onClick={loadAll} disabled={loading}>
          <RefreshCw className={`h-4 w-4 mr-1.5 ${loading ? "animate-spin" : ""}`} />
          {t("refresh")}
        </Button>
      </div>

      {privacyWarnings.length > 0 && (
        <div className="rounded-lg border border-amber-500/40 bg-amber-500/10 p-4 flex items-start gap-3">
          <AlertTriangle className="h-5 w-5 text-amber-500 shrink-0 mt-0.5" />
          <div className="text-sm space-y-1">
            <div className="font-medium text-amber-700 dark:text-amber-300">
              {t("rooms.privacyWarningTitle")}
            </div>
            <p className="text-muted-foreground">
              {t("rooms.privacyWarningBody", { bots: privacyWarnings.join(", ") })}
            </p>
          </div>
        </div>
      )}

      {/* Room Form */}
      <div className="rounded-lg border bg-card p-4 md:p-5 space-y-4">
        <div className="flex items-center justify-between">
          <h2 className="text-base font-medium">
            {editingId ? t("rooms.editRoom") : t("rooms.createRoom")}
          </h2>
          {editingId && (
            <Button variant="ghost" size="sm" onClick={resetForm}>
              {t("rooms.cancelEdit")}
            </Button>
          )}
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-3 gap-4">
          <div className="space-y-1.5">
            <Label>{t("rooms.platform")}</Label>
            <Input
              className="text-base md:text-sm"
              value={platform}
              onChange={(e) => setPlatform(e.target.value)}
              placeholder="telegram"
            />
          </div>
          <div className="space-y-1.5">
            <Label>{t("rooms.chatId")}</Label>
            <Input
              className="text-base md:text-sm"
              value={chatId}
              onChange={(e) => setChatId(e.target.value)}
              placeholder="-1001234567890"
            />
          </div>
          <div className="space-y-1.5">
            <Label>{t("rooms.topicId")}</Label>
            <Input
              className="text-base md:text-sm"
              value={topicId}
              onChange={(e) => setTopicId(e.target.value)}
              placeholder={t("rooms.optional")}
            />
          </div>
          <div className="space-y-1.5">
            <Label>{t("rooms.mode")}</Label>
            <select
              className="w-full h-9 rounded-md border bg-background px-3 text-base md:text-sm"
              value={mode}
              onChange={(e) => setMode(e.target.value as "fixed" | "auto")}
            >
              <option value="auto">{t("rooms.modeAuto")}</option>
              <option value="fixed">{t("rooms.modeFixed")}</option>
            </select>
          </div>
          <div className="space-y-1.5">
            <Label>{t("rooms.maxResponders")}</Label>
            <Input
              className="text-base md:text-sm"
              type="number"
              min={1}
              max={5}
              value={maxResponders}
              onChange={(e) => setMaxResponders(e.target.value)}
            />
          </div>
          <div className="space-y-1.5">
            <Label>{t("rooms.fallbackAgent")}</Label>
            <Input
              className="text-base md:text-sm"
              value={fallbackAgent}
              onChange={(e) => setFallbackAgent(e.target.value)}
              placeholder={t("rooms.optional")}
            />
          </div>
        </div>

        <div className="flex items-center gap-2">
          <Switch checked={silentIfNone} onCheckedChange={setSilentIfNone} id="silent-if-none" />
          <Label htmlFor="silent-if-none">{t("rooms.silentIfNone")}</Label>
        </div>

        {/* Members */}
        <div className="space-y-3 pt-2 border-t">
          <div className="flex items-center justify-between">
            <Label className="text-sm font-medium">{t("rooms.members")}</Label>
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => setMembers((prev) => [...prev, emptyMember()])}
            >
              <Plus className="h-4 w-4 mr-1" />
              {t("rooms.addMember")}
            </Button>
          </div>

          <div className="space-y-3">
            {members.map((m, idx) => (
              <div
                key={idx}
                className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3 p-3 rounded-md border bg-muted/20"
              >
                <Input
                  className="text-base md:text-sm"
                  placeholder={t("rooms.channelInstanceId")}
                  value={m.channelInstanceId}
                  onChange={(e) =>
                    setMembers((prev) =>
                      prev.map((item, i) => (i === idx ? { ...item, channelInstanceId: e.target.value } : item)),
                    )
                  }
                />
                <Input
                  className="text-base md:text-sm"
                  placeholder={t("rooms.agentId")}
                  value={m.agentId}
                  onChange={(e) =>
                    setMembers((prev) =>
                      prev.map((item, i) => (i === idx ? { ...item, agentId: e.target.value } : item)),
                    )
                  }
                />
                <Input
                  className="text-base md:text-sm"
                  placeholder={t("rooms.botUsername")}
                  value={m.botUsername ?? ""}
                  onChange={(e) =>
                    setMembers((prev) =>
                      prev.map((item, i) => (i === idx ? { ...item, botUsername: e.target.value } : item)),
                    )
                  }
                />
                <div className="flex gap-2">
                  <Textarea
                    className="text-base md:text-sm min-h-9 h-9 py-1.5"
                    placeholder={t("rooms.roleDescription")}
                    value={m.roleDescription}
                    onChange={(e) =>
                      setMembers((prev) =>
                        prev.map((item, i) => (i === idx ? { ...item, roleDescription: e.target.value } : item)),
                      )
                    }
                  />
                  {members.length > 1 && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      onClick={() => setMembers((prev) => prev.filter((_, i) => i !== idx))}
                    >
                      <Trash2 className="h-4 w-4 text-destructive" />
                    </Button>
                  )}
                </div>
              </div>
            ))}
          </div>
        </div>

        <div className="flex justify-end">
          <Button onClick={handleSave} disabled={saving}>
            {saving ? t("rooms.saving") : t("rooms.saveRoom")}
          </Button>
        </div>
      </div>

      {/* Configured Rooms */}
      <div className="rounded-lg border bg-card p-4 md:p-5 space-y-3">
        <h2 className="text-base font-medium">{t("rooms.configuredRooms")}</h2>
        {rooms.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t("rooms.noRooms")}</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[600px] text-sm">
              <thead>
                <tr className="border-b text-left text-muted-foreground">
                  <th className="py-2 pr-3">{t("rooms.platform")}</th>
                  <th className="py-2 pr-3">{t("rooms.chatId")}</th>
                  <th className="py-2 pr-3">{t("rooms.mode")}</th>
                  <th className="py-2 pr-3">{t("rooms.members")}</th>
                  <th className="py-2 text-right">{t("rooms.actions")}</th>
                </tr>
              </thead>
              <tbody>
                {rooms.map((room) => (
                  <tr key={room.id} className="border-b last:border-0">
                    <td className="py-2 pr-3">{room.platform}</td>
                    <td className="py-2 pr-3 font-mono text-xs">
                      {room.chatId}
                      {room.topicId ? ` (${room.topicId})` : ""}
                    </td>
                    <td className="py-2 pr-3">
                      <Badge variant={room.mode === "auto" ? "default" : "secondary"}>
                        {room.mode}
                      </Badge>
                    </td>
                    <td className="py-2 pr-3">
                      {(room.members ?? []).map((m) => m.agentId).join(", ") || "-"}
                    </td>
                    <td className="py-2 text-right space-x-2">
                      <Button variant="outline" size="sm" onClick={() => editRoom(room)}>
                        {t("rooms.edit")}
                      </Button>
                      <Button variant="ghost" size="sm" onClick={() => handleDelete(room.id)}>
                        <Trash2 className="h-4 w-4 text-destructive" />
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {/* Decision History (privacy-safe: no message text stored) */}
      <div className="rounded-lg border bg-card p-4 md:p-5 space-y-3">
        <div>
          <h2 className="text-base font-medium">{t("rooms.decisionsTitle")}</h2>
          <p className="text-xs text-muted-foreground">{t("rooms.decisionsPrivacyNote")}</p>
        </div>
        {decisions.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t("rooms.noDecisions")}</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[600px] text-sm">
              <thead>
                <tr className="border-b text-left text-muted-foreground">
                  <th className="py-2 pr-3">{t("rooms.time")}</th>
                  <th className="py-2 pr-3">{t("rooms.chatId")}</th>
                  <th className="py-2 pr-3">{t("rooms.decidedAgents")}</th>
                  <th className="py-2 pr-3">{t("rooms.scores")}</th>
                  <th className="py-2 text-right">{t("rooms.latency")}</th>
                </tr>
              </thead>
              <tbody>
                {decisions.map((d) => (
                  <tr key={d.id} className="border-b last:border-0">
                    <td className="py-2 pr-3 text-xs text-muted-foreground">
                      {new Date(d.createdAt).toLocaleString()}
                    </td>
                    <td className="py-2 pr-3 font-mono text-xs">{d.chatId}</td>
                    <td className="py-2 pr-3">
                      {d.decidedAgents && d.decidedAgents.length > 0
                        ? d.decidedAgents.join(", ")
                        : t("rooms.silent")}
                    </td>
                    <td className="py-2 pr-3 font-mono text-xs">
                      {Object.entries(d.probs ?? {})
                        .map(([k, v]) => `${k}:${v.toFixed(2)}`)
                        .join(" ")}
                    </td>
                    <td className="py-2 text-right font-mono text-xs">{d.latencyMs}ms</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </div>
  );
}
