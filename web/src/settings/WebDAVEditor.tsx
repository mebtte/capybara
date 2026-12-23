import { Button, Form, Input, InputGroup, Label, Modal, Spinner, TextField } from "@heroui/react";
import { useState } from "react";
import { message, SessionError } from "../api/session";
import { changeWebDAV, validAddress, type WebDAVCommand, type WebDAVSettings } from "../api/webdav";
import { Icon } from "../components/Icon";

interface Props {
  saved: WebDAVSettings;
  close: () => void;
  reload: () => void;
  apply: (result: WebDAVSettings | null) => void;
}

export function WebDAVEditor({ saved, close, reload, apply }: Props) {
  const [draft, setDraft] = useState({ address: saved.address, username: saved.username, password: "" });
  const [visible, setVisible] = useState(false);
  const [clearing, setClearing] = useState(false);
  const [sending, setSending] = useState<WebDAVCommand["action"]>();
  const [stale, setStale] = useState(false);
  const [error, setError] = useState("");
  const [tested, setTested] = useState(false);
  const address = draft.address.trim();
  const { username, password } = draft;
  const same = address.replace(/\/?$/, "/") === saved.address && username === saved.username;
  const invalidAddress = !validAddress(address);
  const needsName = !!password && !username;
  const locked = stale || !!sending;
  const disabled = locked || invalidAddress || needsName;

  function edit(patch: Partial<typeof draft>) {
    setDraft({ ...draft, ...patch });
    setTested(false);
    setError("");
  }

  async function submit(action: WebDAVCommand["action"]) {
    if (locked || (action !== "clear" && disabled) || (action === "save" && same && !password)) return;
    setSending(action);
    setError("");
    setTested(false);
    try {
      // 测试仅使用本次草稿. 服务端根据原版本和地址决定是否沿用已保存凭据.
      const fields = action === "clear" ? { address: "", username: "", password: "" } : { address, username, password };
      const result = await changeWebDAV({ action, revision: saved.revision, ...fields });
      if (action === "test" && result) setTested(true);
      else { apply(result); close(); }
    } catch (cause) {
      setStale(cause instanceof SessionError && cause.status === 412);
      setError(message(cause));
    } finally {
      setSending(undefined);
    }
  }

  return (
    <Modal.Backdrop isOpen isDismissable={!sending} isKeyboardDismissDisabled={!!sending}
      onOpenChange={open => { if (!open && !sending) (stale ? reload : close)(); }}>
      <Modal.Container placement="center" size="md" scroll="inside">
        <Modal.Dialog>
          <Form onSubmit={event => { event.preventDefault(); void submit(clearing ? "clear" : "save"); }}>
            <Modal.Header>
              <Modal.Heading>{clearing ? "清除 WebDAV 配置" : saved.address ? "编辑 WebDAV" : "配置 WebDAV"}</Modal.Heading>
            </Modal.Header>
            <Modal.Body className="flex flex-col gap-4 wrap-anywhere text-sm">
              {clearing ? (
                <>
                  <p>确认清除本机保存的地址 <bdi>{saved.address}</bdi> 和登录凭据? 远端文件将保留.</p>
                  <p className="text-muted">请先关闭定时任务的自动备份, 以及分流规则, 域名规则和自定义订阅的 WebDAV 同步.</p>
                </>
              ) : (
                <>
                  <TextField fullWidth autoFocus value={draft.address} isReadOnly={locked}
                    isInvalid={!!address && invalidAddress} onChange={address => edit({ address })}>
                    <Label>WebDAV 地址</Label>
                    <Input inputMode="url" placeholder="https://dav.example.com/dav/" spellCheck={false}
                      autoCapitalize="none" autoComplete="off" />
                    {address && invalidAddress && (
                      <p className="text-danger">请输入完整的 HTTP 或 HTTPS 目录地址, 账号和密码请单独填写.</p>
                    )}
                  </TextField>
                  <TextField fullWidth value={username} isReadOnly={locked} isInvalid={needsName}
                    onChange={username => edit({ username })}>
                    <Label>用户名</Label>
                    <Input autoCapitalize="none" autoComplete="off" spellCheck={false} placeholder="匿名访问时留空" />
                    {needsName && <p className="text-danger">请填写密码对应的用户名.</p>}
                  </TextField>
                  {saved.address && !same && !invalidAddress && (
                    <p role="status" className="text-warning-soft-foreground bg-warning-soft rounded-lg p-3">
                      更换地址或用户名时请先关闭定时任务的自动备份. 保存后, 已开启同步的内容将与新目录首次合并.
                    </p>
                  )}
                  <TextField fullWidth type={visible ? "text" : "password"} value={password} isReadOnly={locked}
                    autoComplete="new-password" onChange={password => edit({ password })}>
                    <Label>密码</Label>
                    <InputGroup fullWidth>
                      <InputGroup.Input autoCapitalize="none" spellCheck={false}
                        placeholder={same && saved.hasPassword ? "留空保留原密码" : "密码或应用专用密码"} />
                      <InputGroup.Suffix>
                        <Button type="button" variant="ghost" size="sm" isIconOnly aria-label={visible ? "隐藏密码" : "显示密码"}
                          onPress={() => setVisible(!visible)}><Icon name={visible ? "eyeOff" : "eye"} /></Button>
                      </InputGroup.Suffix>
                    </InputGroup>
                  </TextField>
                  {saved.address && (
                    <Button type="button" size="sm" variant="ghost" className="self-end text-danger" isDisabled={locked}
                      onPress={() => { setError(""); setClearing(true); }}>清除配置</Button>
                  )}
                  {tested && <p role="status" className="text-accent">连接成功, 已验证文件读写和并发修改保护.</p>}
                </>
              )}
              {error && <p role="alert" className="text-danger">{error}</p>}
            </Modal.Body>
            <Modal.Footer>
              {stale ? <Button type="button" onPress={reload}>重新加载</Button> : (
                <>
                  {!clearing && (
                    <Button type="button" className="mr-auto" size="sm" variant="secondary" isDisabled={disabled}
                      isPending={sending === "test"} onPress={() => submit("test")}>
                      {sending === "test" ? <Spinner size="sm" color="current" /> : <Icon name="activity" />}测试连接
                    </Button>
                  )}
                  <Button type="button" variant="secondary" isDisabled={locked} onPress={close}>取消</Button>
                  <Button type="submit" variant={clearing ? "danger" : "primary"} isPending={!!sending && sending !== "test"}
                    isDisabled={clearing ? locked : disabled || (same && !password)}>
                    {sending && sending !== "test" && <Spinner size="sm" color="current" />}{clearing ? "确认清除" : "保存"}
                  </Button>
                </>
              )}
            </Modal.Footer>
          </Form>
        </Modal.Dialog>
      </Modal.Container>
    </Modal.Backdrop>
  );
}
