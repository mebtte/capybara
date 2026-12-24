import type { DnsPage as Page } from "../components/navigation";
import DohCard from "../doh/DohCard";
import { HostsPage } from "../hosts/HostsPage";
import { DnsOverview } from "./DnsOverview";
import { StatsContext, useDnsReport } from "./useDnsStats";

export default function DnsPage({ page, onChange }: { page: Page; onChange: (session: null) => void }) {
  const stats = useDnsReport(onChange, page !== "dns-doh");
  if (page === "dns-doh") return <DohCard onChange={onChange} />;
  return (
    <StatsContext value={stats}>
      {page === "dns" ? <DnsOverview onChange={onChange} /> : <HostsPage onChange={onChange} />}
    </StatsContext>
  );
}
