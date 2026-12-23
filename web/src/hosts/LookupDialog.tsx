import { Button, Form, Input, Label, Modal, Spinner, TextField } from "@heroui/react";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { actions } from "../api/dnsConfig";
import { lookupDnsRule, type Lookup } from "../api/dnsRules";
import { canonicalName } from "../api/hosts";
import { message } from "../api/session";

export function LookupDialog({ close, onChange }: { close: () => void; onChange: (session: null) => void }) {
  const [name, setName] = useState("");
  const [result, setResult] = useState<Lookup>();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const request = useRef<AbortController | undefined>(undefined);
  useEffect(() => () => request.current?.abort(), []);
  const valid = !!canonicalName(name.trim());
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (busy || !valid) return;
    setBusy(true);
    setError("");
    setResult(undefined);
    const controller = new AbortController();
    request.current = controller;
    try {
      const data = await lookupDnsRule(name, AbortSignal.any([controller.signal, AbortSignal.timeout(15000)]));
      if (!data) return onChange(null);
      setResult(data);
    } catch (cause) {
      if (!controller.signal.aborted) setError(message(cause));
    } finally {
      setBusy(false);
    }
  }
  return (
    <Modal.Backdrop isOpen onOpenChange={open => { if (!open) close(); }}>
      <Modal.Container placement="center" size="md" scroll="inside">
        <Modal.Dialog>
          <Form onSubmit={submit}>
            <Modal.Header><Modal.Heading>查询域名规则</Modal.Heading></Modal.Header>
            <Modal.Body className="flex flex-col gap-3 text-sm wrap-anywhere">
              <TextField fullWidth autoFocus value={name} isReadOnly={busy}
                onChange={value => { setName(value); setResult(undefined); setError(""); }}>
                <Label>域名</Label><Input placeholder="ads.example.com" autoComplete="off" autoCapitalize="none" spellCheck={false} />
              </TextField>
              {name && !valid && <p role="alert" className="text-danger">请输入有效的主机名或域名.</p>}
              {error && <p role="alert" className="text-danger">{error}</p>}
              {result && <div role="status" className="space-y-1">
                {result.action === "default" ? <p>按默认 DNS 路径解析.</p> : <>
                  <strong>{actions[result.action]}{result.action === "block" && " (NXDOMAIN)"}</strong>
                  <p>命中规则 <bdi>{result.name}</bdi></p>
                  <p>来源 <bdi>{result.source}</bdi></p>
                  {result.ipv4 && <p>IPv4 {result.ipv4}</p>}
                  {result.ipv6 && <p>IPv6 {result.ipv6}</p>}
                </>}
              </div>}
            </Modal.Body>
            <Modal.Footer>
              <Button variant="secondary" type="button" onPress={close}>关闭</Button>
              <Button type="submit" isPending={busy} isDisabled={!valid}>
                {busy && <Spinner size="sm" color="current" />}查询
              </Button>
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
