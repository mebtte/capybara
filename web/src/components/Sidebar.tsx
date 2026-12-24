import { Button, Drawer, Tooltip } from "@heroui/react";
import { Icon } from "./Icon";
import { isDnsPage, isProxyPage, pages, type Page, type useNavigation } from "./navigation";
import { SidebarGroup } from "./SidebarGroup";
import { SignOutButton } from "./SignOutButton";

const version = import.meta.env.VITE_CAPYBARA_VERSION || "开发版";

interface Props {
  navigation: ReturnType<typeof useNavigation>;
  signingOut: boolean;
  onSignOut: () => Promise<void>;
}

export function Sidebar({ navigation, signingOut, onSignOut }: Props) {
  const { page, collapsed, narrow, drawer, select, setDrawer } = navigation;
  async function signOut() {
    await onSignOut();
    // 成功时会切回登录页. 失败时回到当前页顶部显示错误提示.
    if (narrow) select(page);
  }

  const menu = (
    <>
      <div className="sidebar-brand">
        <img src="/capybara.svg" width="38" height="38" alt={collapsed ? "卡皮巴拉" : ""} />
        {!collapsed && (
          <div className="sidebar-title">
            <span>卡皮巴拉</span>
            <small className="sidebar-version" title={version}>{version}</small>
          </div>
        )}
        {narrow && (
          <Button isIconOnly variant="ghost" className="menu-close" aria-label="关闭主菜单" onPress={() => setDrawer(false)}>
            <Icon name="close" />
          </Button>
        )}
      </div>
      <nav aria-label="主菜单" data-slot={narrow ? "drawer-body" : undefined}>
        {(Object.keys(pages) as Page[]).map(key => {
          if (key === "proxy" || key === "dns") return <SidebarGroup key={key} root={key} navigation={navigation} />;
          if (isProxyPage(key) || isDnsPage(key)) return null;
          const { title, icon } = pages[key];
          return (
            <Tooltip key={key} isDisabled={!collapsed} delay={250}>
              <Button className="sidebar-item" variant={page === key ? "primary" : "ghost"}
                aria-label={title} aria-current={page === key ? "page" : undefined} onPress={() => select(key)}>
                <Icon name={icon} />{!collapsed && title}
              </Button>
              <Tooltip.Content placement="right">{title}</Tooltip.Content>
            </Tooltip>
          );
        })}
        <SignOutButton collapsed={collapsed} signingOut={signingOut} onSignOut={signOut} />
      </nav>
    </>
  );

  if (!narrow) return <aside className="sidebar" data-collapsed={collapsed}>{menu}</aside>;

  // 抽屉通过 Portal 挂载, 由 HeroUI 负责滚动锁定, 焦点恢复和遮罩关闭.
  return (
    <Drawer.Backdrop isOpen={drawer} onOpenChange={setDrawer}>
      <Drawer.Content placement="left">
        <Drawer.Dialog className="sidebar menu-drawer" aria-label="主菜单">{menu}</Drawer.Dialog>
      </Drawer.Content>
    </Drawer.Backdrop>
  );
}
