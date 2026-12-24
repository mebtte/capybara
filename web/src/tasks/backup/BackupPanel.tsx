import { Button } from "@heroui/react";
import { useState } from "react";
import type { Snapshot } from "../../api/tasks";
import { Icon } from "../../components/Icon";
import { SyncShortcut } from "../../webdav/SyncPanel";
import type { Sync } from "../../webdav/useSync";
import { RemoteDialog } from "./RemoteDialog";

interface Props {
  sync: Sync;
  snapshot: Snapshot;
  onChange: (session: null) => void;
  refresh: () => void;
}

export function BackupPanel({ sync, ...props }: Props) {
  const [remote, setRemote] = useState(false);
  return (
    <>
      <SyncShortcut sync={sync}>
        <Button size="sm" variant="secondary" isDisabled={sync.locked} onPress={() => setRemote(true)}>
          <Icon name="cloud" />查看远程
        </Button>
      </SyncShortcut>
      {remote && <RemoteDialog {...props} close={() => setRemote(false)} />}
    </>
  );
}
