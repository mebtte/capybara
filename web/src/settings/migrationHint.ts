export function migrationHint(reason?: string, path?: string) {
  switch (reason) {
    case "migration_procd":
      return "请核对 procd 中的 capybara 服务. 应只有一个实例, 启动命令为 /usr/bin/capybara.";
    case "migration_boot":
      return `请确认 ${path ?? "/etc/rc.d 中的卡皮巴拉开关机链接"} 指向 /etc/init.d/capybara.`;
    case "migration_directory":
      return `请确认 ${path ?? "/opt/capybara"} 是 root 持有的目录, 且仅 root 可写.`;
    case "migration_program":
      return `请核对 ${path ?? "/usr/bin/capybara"} 的链接目标, 程序版本和权限 (root, 0755).`;
    case "migration_script":
      return `请核对 ${path ?? "/etc/init.d/capybara"} 的链接目标和启动脚本权限 (root, 0755).`;
    case "migration_script_content":
      return `${path ?? "/etc/init.d/capybara"} 与内置启动脚本内容不同. 请先备份并核对自定义设置.`;
    case "migration_data":
      return "请核对 /etc/capybara 和 /opt/capybara/data 的链接关系及数据目录权限 (root, 0700).";
    case "migration_occupied":
      return path === "/opt/capybara/data"
        ? "/etc/capybara 和 /opt/capybara/data 同时存在. 请先备份两处数据, 再核对要保留的数据库."
        : `迁移目标 ${path ?? "/opt/capybara"} 已被占用. 请先备份并核对原文件和目标文件.`;
    case "migration_hooks":
      return `请核对 ${path ?? "管理入口和设备限速文件"} 的内容, 权限和链接目标.`;
    case "migration_update":
      return `${path ?? "/etc/capybara"} 中仍有旧版更新记录. 请先完成更新恢复.`;
    case "migration_uninstall":
      return `请核对卸载记录 ${path ?? "/etc/init.d/.capybara-uninstall.pending"}, 确认服务安装状态.`;
    case "migration_filesystem":
      return `请检查挂载点. ${path ?? "原安装文件"} 和 /opt/capybara 需要位于同一文件系统.`;
    case "migration_exchange":
      return `请确认 ${path ?? "/opt/capybara"} 所在的文件系统支持原子交换文件和链接.`;
    default:
      return path ? `请核对 ${path} 的内容, 权限和链接目标.`
        : "请核对原安装文件和 /opt/capybara 中的文件及链接后重新检查.";
  }
}
