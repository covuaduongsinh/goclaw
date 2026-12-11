import { useCallback, useEffect, useState } from "react";
import i18next from "i18next";
import { useWs } from "@/hooks/use-ws";
import { Methods } from "@/api/protocol";
import { toast } from "@/stores/use-toast-store";
import { userFriendlyError } from "@/lib/error-utils";

export type DepartmentReach = "open" | "chiefs" | "closed";

export interface DepartmentMember {
  agentKey: string;
  agentId: string;
  displayName: string;
  emoji?: string;
  agentType: string;
  isChief: boolean;
  managedDepartments?: string[];
}

export interface DepartmentCard {
  name: string;
  chiefs: string[];
  members: DepartmentMember[];
}

export interface DepartmentsMap {
  policy: { reach: DepartmentReach; blocked?: [string, string][] };
  departments: DepartmentCard[];
  unassigned: DepartmentMember[];
  edges: { from: string; to: string }[];
  edgeCount: number;
}

export interface DepartmentAssignment {
  agent: string;
  department: string;
  isChief: boolean;
  managedDepartments?: string[];
}

export function useDepartments() {
  const ws = useWs();
  const [data, setData] = useState<DepartmentsMap | null>(null);
  const [loading, setLoading] = useState(false);

  const refresh = useCallback(async () => {
    setLoading(true);
    try {
      setData(await ws.call<DepartmentsMap>(Methods.DEPARTMENTS_MAP, {}));
    } catch (err) {
      toast.error(i18next.t("teams:departments.loadFailed"), userFriendlyError(err));
    } finally {
      setLoading(false);
    }
  }, [ws]);

  useEffect(() => {
    refresh();
  }, [refresh]);

  const assign = useCallback(
    async (assignments: DepartmentAssignment[]) => {
      try {
        const res = await ws.call<{ map: DepartmentsMap }>(Methods.DEPARTMENTS_ASSIGN, { assignments });
        setData(res.map);
        toast.success(i18next.t("teams:departments.saved"));
      } catch (err) {
        toast.error(i18next.t("teams:departments.saveFailed"), userFriendlyError(err));
        throw err;
      }
    },
    [ws],
  );

  const setPolicy = useCallback(
    async (reach: DepartmentReach) => {
      try {
        setData(await ws.call<DepartmentsMap>(Methods.DEPARTMENTS_POLICY_SET, { reach }));
        toast.success(i18next.t("teams:departments.saved"));
      } catch (err) {
        toast.error(i18next.t("teams:departments.saveFailed"), userFriendlyError(err));
        throw err;
      }
    },
    [ws],
  );

  return { data, loading, refresh, assign, setPolicy };
}
