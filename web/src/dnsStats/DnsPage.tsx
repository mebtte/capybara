import DohCard from "../doh/DohCard";
import { HostsPage } from "../hosts/HostsPage";
import { StatsContext, useDnsReport } from "./useDnsStats";

export default function DnsPage({ onChange }: { onChange: (session: null) => void }) {
  const stats = useDnsReport(onChange);
  return (
    <StatsContext value={stats}>
      <div className="flex flex-col gap-4">
        <DohCard onChange={onChange} />
        <HostsPage onChange={onChange} />
      </div>
    </StatsContext>
  );
}
