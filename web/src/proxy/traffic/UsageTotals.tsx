import { formatBytes, type Bytes } from "../../api/traffic";
import { Icon } from "../../components/Icon";
import { total } from "./selection";

export function UsageTotals({ value }: { value?: Bytes | null }) {
  return (
    <dl className="proxy-usage-totals" aria-live="polite">
      <div><dt><Icon name="arrow" />下载</dt><dd>{value ? formatBytes(value.download) : "—"}</dd></div>
      <div><dt><Icon name="arrow" />上传</dt><dd>{value ? formatBytes(value.upload) : "—"}</dd></div>
      <div><dt><Icon name="sum" />合计</dt><dd>{value ? formatBytes(total(value)) : "—"}</dd></div>
    </dl>
  );
}
