import { Button, Dropdown } from "@heroui/react";
import { useEffect, useState } from "react";
import { Icon } from "./Icon";
import { dnsPages, pages, proxyPages, type Page, type useNavigation } from "./navigation";

const groups = {
  proxy: { title: "代理", items: proxyPages },
  dns: { title: "DNS", items: dnsPages },
};

interface Props {
  root: keyof typeof groups;
  navigation: ReturnType<typeof useNavigation>;
}

export function SidebarGroup({ root, navigation }: Props) {
  const { page, narrow, collapsed, select } = navigation;
  const { title, items } = groups[root];
  const { icon } = pages[root];
  const id = root + "-menu";
  const children = (Object.keys(items) as Page[]).map(key => ({
    key, title: key === root ? "概览" : pages[key].title,
  }));
  const active = Object.hasOwn(items, page);
  const [open, setOpen] = useState(active);
  useEffect(() => { if (active) setOpen(true); }, [active, page]);

  if (collapsed) return (
    <Dropdown>
      <Button isIconOnly variant={active ? "primary" : "ghost"} className="sidebar-item" aria-label={title}>
        <Icon name={icon} />
      </Button>
      <Dropdown.Popover placement="right top" className="min-w-36">
        <Dropdown.Menu aria-label={title}>
          {children.map(({ key, title }) => (
            <Dropdown.Item key={key} id={key} textValue={title} onAction={() => select(key)}>
              {title}{page === key && <Icon name="check" />}
            </Dropdown.Item>
          ))}
        </Dropdown.Menu>
      </Dropdown.Popover>
    </Dropdown>
  );

  // 手机抽屉展开后保留菜单, 选定子页再关闭. 桌面首次展开直接进入概览.
  function toggle() {
    setOpen(!open);
    if (!open && !narrow && !active) select(root);
  }
  return (
    <>
      <Button variant={active && !open ? "primary" : "ghost"} className="sidebar-item" aria-expanded={open}
        onPress={toggle} aria-controls={open ? id : undefined}>
        <Icon name={icon} />{title}<span className={open ? "ml-auto rotate-90" : "ml-auto"}><Icon name="chevron" /></span>
      </Button>
      {open && (
        <div id={id} role="group" aria-label={title} className="flex flex-col gap-1 pl-8">
          {children.map(({ key, title }) => (
            <Button key={key} variant={page === key ? "primary" : "ghost"} className="sidebar-item"
              aria-current={page === key ? "page" : undefined} onPress={() => select(key)}>{title}</Button>
          ))}
        </div>
      )}
    </>
  );
}
