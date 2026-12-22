import { Button, Modal, Spinner, Tooltip } from "@heroui/react";
import { useState } from "react";
import { Icon } from "./Icon";

interface Props {
  collapsed: boolean;
  signingOut: boolean;
  onSignOut: () => Promise<void>;
}

export function SignOutButton({ collapsed, signingOut, onSignOut }: Props) {
  const [open, setOpen] = useState(false);

  // 等待退出请求结束再关闭弹窗, 失败时由当前页面显示错误.
  async function confirm() {
    await onSignOut();
    setOpen(false);
  }

  return (
    <>
      <Tooltip isDisabled={!collapsed} delay={250}>
        <Button className="sidebar-item menu-logout" variant="ghost" aria-label="退出登录"
          aria-haspopup="dialog" onPress={() => setOpen(true)} isPending={signingOut}>
          {signingOut ? <Spinner size="sm" aria-hidden /> : <Icon name="logout" />}
          {!collapsed && "退出登录"}
        </Button>
        <Tooltip.Content placement="right">退出登录</Tooltip.Content>
      </Tooltip>
      <Modal.Backdrop isOpen={open} onOpenChange={setOpen}
        isDismissable={!signingOut} isKeyboardDismissDisabled={signingOut}>
        <Modal.Container placement="center" size="sm">
          <Modal.Dialog>
            <Modal.Header><Modal.Heading>退出登录</Modal.Heading></Modal.Header>
            <Modal.Body>退出后需要重新登录才能管理路由器.</Modal.Body>
            <Modal.Footer>
              <Button autoFocus variant="secondary" isDisabled={signingOut} onPress={() => setOpen(false)}>取消</Button>
              <Button isPending={signingOut} onPress={confirm}>
                {signingOut && <Spinner size="sm" color="current" />}{signingOut ? "正在退出" : "确认退出"}
              </Button>
            </Modal.Footer>
          </Modal.Dialog>
        </Modal.Container>
      </Modal.Backdrop>
    </>
  );
}
