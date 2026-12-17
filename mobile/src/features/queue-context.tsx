import { useQuery, useQueryClient } from "@tanstack/react-query";
import { createContext, useContext, useEffect, useMemo, useSyncExternalStore, type ReactNode } from "react";
import { useSession } from "./session-context";
import { TransferQueue } from "./queue";

const Context = createContext<TransferQueue | null>(null);

export function QueueProvider({ children }: { children: ReactNode }) {
  const { client, guard } = useSession();
  const qc = useQueryClient();
  const me = useQuery({ queryKey: ["me"], queryFn: () => client!.me(), enabled: !!client, retry: false });
  useEffect(() => { if (me.error) guard(me.error); }, [me.error, guard]);
  const owner = me.data?.id;
  const queue = useMemo(() => owner && client ? new TransferQueue(owner, client, guard, bucket => {
    void qc.invalidateQueries({ queryKey: ["list", bucket] });
  }) : null, [client, guard, qc, owner]);
  useEffect(() => queue?.start(), [queue]);
  return <Context.Provider value={queue}>{children}</Context.Provider>;
}

const noop = () => () => {};
const zero = () => 0;
export function useQueue() {
  const queue = useContext(Context);
  useSyncExternalStore(queue?.subscribe ?? noop, queue?.snapshot ?? zero);
  return queue;
}
