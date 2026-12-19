import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { ComponentType, CSSProperties } from 'react';
import { useLocation, useNavigate } from 'react-router';
import { useTranslation } from 'react-i18next';
import { Drawer, Layout, Menu, Tooltip } from 'antd';
import type { MenuProps } from 'antd';
import {
  ApartmentOutlined,
  CloseOutlined,
  CloudServerOutlined,
  ClusterOutlined,
  CodeOutlined,
  DatabaseOutlined,
  DesktopOutlined,
  DiscordOutlined,
  HeartOutlined,
  LogoutOutlined,
  MailOutlined,
  MenuOutlined,
  MoonFilled,
  MoonOutlined,
  PushpinFilled,
  PushpinOutlined,
  ReadOutlined,
  SafetyCertificateOutlined,
  SafetyOutlined,
  SearchOutlined,
  SettingOutlined,
  SunOutlined,
  SwapOutlined,
  TelegramFilled,
  ThunderboltOutlined,
  WechatOutlined,
} from '@ant-design/icons';

import { endPanelSession } from '@/api/inboundInvalidation';
import firehawkMark from '@/assets/firehawk-mark.png';
import { HttpUtil } from '@/utils';
import { formatPanelVersion, getFirehawkVersionInfo } from '@/lib/panel-version';
import { getLanguageDirection } from '@/i18n/react';
import { pauseAnimationsUntilLeave, themeModeKey, useTheme } from '@/hooks/useTheme';
import type { ThemeMode } from '@/hooks/useTheme';
import { useAllSettings } from '@/api/queries/useAllSettings';
import { useCommandPalette } from '@/components/command-palette/useCommandPalette';
import { PANEL_ROUTES } from '@/routes/panelRoutes';
import './AppSidebar.css';

const SHORTCUT_MODIFIER = /Mac|iPhone|iPad|iPod/.test(navigator.userAgent) ? '⌘' : 'Ctrl';
const TELEGRAM_URL = 'https://t.me/Firehawkvpn';
const LOGOUT_KEY = '__logout__';
const RAIL_WIDTH = 72;

const QUICK_ACTION_PATHS = new Set(['/over-tun', '/branding', '/smart-direct']);

const QUICK_ACTIONS = [
  {
    path: '/over-tun',
    variant: 'emerald',
    badge: 'v2.1',
    icon: SwapOutlined,
    labelKey: 'menu.overTun',
    fallback: 'Over-Tun',
  },
  {
    path: '/branding',
    variant: 'sky',
    badge: 'SSL',
    icon: SafetyCertificateOutlined,
    labelKey: 'menu.branding',
    fallback: 'Domains & SSL',
  },
  {
    path: '/smart-direct',
    variant: 'amber',
    badge: 'Direct',
    icon: ThunderboltOutlined,
    labelKey: 'menu.smartDirect',
    fallback: 'Smart Direct',
  },
] as const;
const SIDER_WIDTH = 220;
const SIDEBAR_PINNED_KEY = 'sidebar-pinned';

let hoveredAcrossRemounts = false;

function SupportButton({ href, ariaLabel }: { href: string; ariaLabel: string }) {
  if (!href) return null;
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      className="sidebar-docs"
      aria-label={ariaLabel}
      title={ariaLabel}
    >
      <HeartOutlined aria-hidden />
    </a>
  );
}

function DocsButton({ href, ariaLabel }: { href: string; ariaLabel: string }) {
  if (!href) return null;
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      className="sidebar-docs"
      aria-label={ariaLabel}
      title={ariaLabel}
    >
      <ReadOutlined aria-hidden />
    </a>
  );
}

function VersionBadge({ collapsed }: { collapsed?: boolean }) {
  const info = getFirehawkVersionInfo();
  const productLabel = formatPanelVersion(info.productVersion);
  const coreLabel = formatPanelVersion(info.coreVersion);
  const fullLabel = `${info.productName} ${productLabel} · Core ${coreLabel}`;
  return (
    <a
      href={TELEGRAM_URL}
      target="_blank"
      rel="noopener noreferrer"
      className="sider-version"
      aria-label={`${fullLabel} - Telegram`}
      title={fullLabel}
    >
      <TelegramFilled aria-hidden />
      {!collapsed && (
        <span className="sider-version-text">
          {productLabel} · Core {coreLabel}
        </span>
      )}
    </a>
  );
}

function ThemeCycleButton({
  id,
  mode,
  isDark,
  isUltra,
  onCycle,
  ariaLabel,
}: {
  id: string;
  mode: ThemeMode;
  isDark: boolean;
  isUltra: boolean;
  onCycle: () => void;
  ariaLabel: string;
}) {
  const icon =
    mode === 'system' ? (
      <DesktopOutlined aria-hidden />
    ) : !isDark ? (
      <SunOutlined aria-hidden />
    ) : !isUltra ? (
      <MoonOutlined aria-hidden />
    ) : (
      <MoonFilled aria-hidden />
    );
  return (
    <button
      id={id}
      type="button"
      className="sidebar-theme-cycle"
      aria-label={ariaLabel}
      title={ariaLabel}
      onClick={onCycle}
    >
      {icon}
    </button>
  );
}

function readSidebarPinned() {
  try {
    return localStorage.getItem(SIDEBAR_PINNED_KEY) === 'true';
  } catch {
    return false;
  }
}

function saveSidebarPinned(pinned: boolean) {
  try {
    localStorage.setItem(SIDEBAR_PINNED_KEY, String(pinned));
  } catch {}
}

export interface AppSidebarProps {
  confirmLeave?: (action: () => void | Promise<void>) => void;
}

export default function AppSidebar({ confirmLeave }: AppSidebarProps = {}) {
  const { t, i18n } = useTranslation();
  const isRtl = getLanguageDirection(i18n.language) === 'rtl';
  const { mode, isDark, isUltra, cycleTheme: advanceTheme } = useTheme();
  const { open: openCommandPalette } = useCommandPalette();
  const navigate = useNavigate();
  const { pathname, hash } = useLocation();
  const { allSetting } = useAllSettings();
  const showSubFormats = !!(allSetting.subJsonEnable || allSetting.subClashEnable);
  const showSubBalancers = !!allSetting.subJsonEnable;
  const supportUrl = (allSetting.subSupportUrl || '').trim();
  const docsUrl = '';

  const [hovered, setHovered] = useState(() => hoveredAcrossRemounts);
  const [pinned, setPinned] = useState(readSidebarPinned);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const railCollapsed = !hovered && !pinned;
  const railStyle = useMemo(
    () => ({ '--sider-rail': `${pinned ? SIDER_WIDTH : RAIL_WIDTH}px` }) as CSSProperties,
    [pinned],
  );
  const rootRef = useRef<HTMLDivElement>(null);

  const updateHovered = useCallback((value: boolean) => {
    hoveredAcrossRemounts = value;
    setHovered(value);
  }, []);

  const togglePinned = useCallback(() => {
    const next = !pinned;
    saveSidebarPinned(next);
    setPinned(next);
  }, [pinned]);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      const el = rootRef.current;
      if (el) updateHovered(el.matches(':hover'));
    }, 150);
    return () => window.clearTimeout(timer);
  }, [updateHovered]);

  const currentTheme: 'light' | 'dark' = isDark ? 'dark' : 'light';

  const tabs = useMemo<{ key: string; icon: ComponentType; title: string }[]>(
    () => [
      ...PANEL_ROUTES.map((route) => ({
        key: route.path,
        icon: route.icon,
        title: t(route.titleKey),
      })),
      { key: LOGOUT_KEY, icon: LogoutOutlined, title: t('logout') },
    ],
    [t],
  );

  const navItems = useMemo(
    () => tabs.filter((tab) => tab.key !== LOGOUT_KEY && !QUICK_ACTION_PATHS.has(tab.key)),
    [tabs],
  );
  const utilItems = useMemo(() => tabs.filter((tab) => tab.key === LOGOUT_KEY), [tabs]);

  const settingsChildren = useMemo<NonNullable<MenuProps['items']>>(() => {
    const children: NonNullable<MenuProps['items']> = [
      {
        key: '/settings#general',
        icon: <SettingOutlined aria-hidden />,
        label: t('pages.settings.panelSettings'),
      },
      {
        key: '/settings#security',
        icon: <SafetyOutlined aria-hidden />,
        label: t('pages.settings.securitySettings'),
      },
      {
        key: '/settings#telegram',
        icon: <TelegramFilled aria-hidden />,
        label: t('pages.settings.TGBotSettings'),
      },
      {
        key: '/settings#email',
        icon: <MailOutlined aria-hidden />,
        label: t('pages.settings.emailSettings'),
      },
      {
        key: '/settings#discord',
        icon: <DiscordOutlined aria-hidden />,
        label: t('pages.settings.discordSettings'),
      },
      {
        key: '/settings#wechat',
        icon: <WechatOutlined aria-hidden />,
        label: t('pages.settings.wechatSettings'),
      },
      {
        key: '/settings#subscription',
        icon: <CloudServerOutlined aria-hidden />,
        label: t('pages.settings.subSettings'),
      },
    ];
    if (showSubFormats) {
      children.push({
        key: '/settings#subscription-formats',
        icon: <CodeOutlined aria-hidden />,
        label: t('menu.subFormats'),
      });
    }
    if (showSubBalancers) {
      children.push({
        key: '/settings#subscription-balancers',
        icon: <ApartmentOutlined aria-hidden />,
        label: t('pages.settings.subBalancers.menu'),
      });
    }
    return children;
  }, [t, showSubFormats, showSubBalancers]);

  const xrayChildren = useMemo<NonNullable<MenuProps['items']>>(
    () => [
      {
        key: '/xray#basic',
        icon: <SettingOutlined aria-hidden />,
        label: t('pages.xray.basicTemplate'),
      },
      {
        key: '/xray#balancer',
        icon: <ClusterOutlined aria-hidden />,
        label: t('pages.xray.Balancers'),
      },
      { key: '/xray#dns', icon: <DatabaseOutlined aria-hidden />, label: 'DNS' },
      {
        key: '/xray#advanced',
        icon: <CodeOutlined aria-hidden />,
        label: t('pages.xray.advancedTemplate'),
      },
    ],
    [t],
  );

  const settingsActive = pathname === '/settings';
  const xrayActive = pathname === '/xray';
  const selectedKey = settingsActive
    ? `/settings${hash || '#general'}`
    : xrayActive
      ? `/xray${hash || '#basic'}`
      : pathname === ''
        ? '/'
        : pathname;

  const openSubmenu = settingsActive ? '/settings' : xrayActive ? '/xray' : null;
  const [openKeys, setOpenKeys] = useState<string[]>(() => (openSubmenu ? [openSubmenu] : []));
  const [prevOpenSubmenu, setPrevOpenSubmenu] = useState(openSubmenu);
  if (openSubmenu !== prevOpenSubmenu) {
    setPrevOpenSubmenu(openSubmenu);
    if (openSubmenu && !openKeys.includes(openSubmenu)) {
      setOpenKeys([...openKeys, openSubmenu]);
    }
  }

  const toMenuItems = useCallback(
    (items: typeof tabs): MenuProps['items'] =>
      items.map((tab) => {
        const Icon = tab.icon;
        if (tab.key === '/settings') {
          return {
            key: tab.key,
            icon: <Icon aria-hidden />,
            label: tab.title,
            children: settingsChildren,
          };
        }
        if (tab.key === '/xray') {
          return {
            key: tab.key,
            icon: <Icon aria-hidden />,
            label: tab.title,
            children: xrayChildren,
          };
        }
        return { key: tab.key, icon: <Icon aria-hidden />, label: tab.title, title: '' };
      }),
    [settingsChildren, xrayChildren],
  );

  const openLink = useCallback(
    (key: string) => {
      if (key === LOGOUT_KEY) {
        const logout = async () => {
          endPanelSession();
          await HttpUtil.post('/logout');
          window.location.href = window.X_UI_BASE_PATH || '/';
        };
        if (confirmLeave) {
          confirmLeave(logout);
        } else {
          void logout();
        }
        return;
      }
      navigate(key);
    },
    [confirmLeave, navigate],
  );

  const onMenuClick = useCallback<NonNullable<MenuProps['onClick']>>(
    ({ key }) => {
      openLink(String(key));
    },
    [openLink],
  );

  const cycleTheme = useCallback(
    (id: string) => {
      pauseAnimationsUntilLeave(id);
      advanceTheme();
    },
    [advanceTheme],
  );

  const themeLabel = `${t('menu.theme')}: ${t(themeModeKey(mode, isUltra))}`;

  return (
    <div
      ref={rootRef}
      className={`ant-sidebar${pinned ? ' sidebar-pinned' : ''}`}
      style={railStyle}
      onMouseEnter={() => updateHovered(true)}
      onMouseLeave={() => updateHovered(false)}
    >
      <Layout.Sider
        theme={currentTheme}
        width={SIDER_WIDTH}
        collapsedWidth={RAIL_WIDTH}
        collapsed={railCollapsed}
      >
        <div className="sider-brand">
          <div className="brand-block">
            <img
              src={firehawkMark}
              alt="Firehawk VPN"
              width={28}
              height={28}
              className="brand-logo"
            />
            {!railCollapsed && <span className="brand-text">Firehawk</span>}
          </div>
          {!railCollapsed && (
            <div className="brand-actions">
              <button
                type="button"
                className="sidebar-pin"
                aria-label={t('menu.pinSidebar')}
                aria-pressed={pinned}
                title={t(pinned ? 'menu.unpinSidebar' : 'menu.pinSidebar')}
                onClick={togglePinned}
              >
                {pinned ? <PushpinFilled aria-hidden /> : <PushpinOutlined aria-hidden />}
              </button>
              <DocsButton href={docsUrl} ariaLabel={t('menu.docs') || 'Documentation'} />
              <SupportButton href={supportUrl} ariaLabel={t('menu.donate') || 'Support'} />
              <ThemeCycleButton
                id="theme-cycle"
                mode={mode}
                isDark={isDark}
                isUltra={isUltra}
                onCycle={() => cycleTheme('theme-cycle')}
                ariaLabel={themeLabel}
              />
            </div>
          )}
        </div>
        <Tooltip
          title={
            railCollapsed ? t('commandPalette.title') || 'Command Palette (Ctrl + K)' : undefined
          }
          placement={isRtl ? 'left' : 'right'}
        >
          <button
            type="button"
            className={`sidebar-command-trigger${railCollapsed ? ' collapsed' : ''}`}
            onClick={openCommandPalette}
            aria-label={t('commandPalette.title') || 'Command Palette (Ctrl + K)'}
          >
            <span className="sidebar-command-left">
              <SearchOutlined aria-hidden className="sidebar-command-icon" />
              <span className="sidebar-command-text">
                {t('commandPalette.search') || 'Search...'}
              </span>
            </span>
            <span className="sidebar-command-kbd">
              <span className="kbd-cmd">{SHORTCUT_MODIFIER}</span>
              <span className="kbd-key">K</span>
            </span>
          </button>
        </Tooltip>
        <Menu
          theme={currentTheme}
          mode="inline"
          selectedKeys={[selectedKey]}
          openKeys={railCollapsed ? undefined : openKeys}
          onOpenChange={(keys) => {
            if (!railCollapsed) setOpenKeys(keys as string[]);
          }}
          className="sider-nav"
          items={toMenuItems(navItems)}
          onClick={onMenuClick}
        />
        <div className={`fh-quick-dock ${railCollapsed ? 'is-collapsed' : ''}`}>
          {QUICK_ACTIONS.map((action) => {
            const Icon = action.icon;
            const active = pathname === action.path;
            const label = t(action.labelKey) || action.fallback;
            return (
              <Tooltip
                key={action.path}
                placement={isRtl ? 'left' : 'right'}
                title={railCollapsed ? `${label} (${action.badge})` : undefined}
              >
                <button
                  type="button"
                  aria-label={label}
                  className={`fh-quick-btn is-${action.variant}${active ? ' is-active' : ''}`}
                  onClick={() => {
                    navigate(action.path);
                    setHovered(false);
                  }}
                >
                  <span className="fh-quick-icon">
                    <Icon aria-hidden />
                  </span>
                  {!railCollapsed && (
                    <>
                      <span className="fh-quick-label">{label}</span>
                      <span className="fh-quick-badge">{action.badge}</span>
                    </>
                  )}
                </button>
              </Tooltip>
            );
          })}
        </div>
        <Menu
          theme={currentTheme}
          mode="inline"
          selectedKeys={[selectedKey]}
          className="sider-utility"
          items={toMenuItems(utilItems)}
          onClick={onMenuClick}
        />
        <div className="sider-footer">
          <VersionBadge collapsed={railCollapsed} />
        </div>
      </Layout.Sider>

      <Drawer
        placement={isRtl ? 'right' : 'left'}
        closable={false}
        open={drawerOpen}
        rootClassName={currentTheme}
        size="min(82vw, 320px)"
        styles={{
          wrapper: { padding: 0 },
          body: { padding: 0, display: 'flex', flexDirection: 'column', height: '100%' },
          header: { display: 'none' },
        }}
        onClose={() => setDrawerOpen(false)}
      >
        <div className="drawer-header">
          <div className="brand-block">
            <img
              src={firehawkMark}
              alt="Firehawk VPN"
              width={26}
              height={26}
              className="brand-logo"
            />
            <span className="drawer-brand">Firehawk VPN</span>
          </div>
          <div className="drawer-header-actions">
            <DocsButton href={docsUrl} ariaLabel={t('menu.docs') || 'Documentation'} />
            <SupportButton href={supportUrl} ariaLabel={t('menu.donate') || 'Support'} />
            <ThemeCycleButton
              id="theme-cycle-drawer"
              mode={mode}
              isDark={isDark}
              isUltra={isUltra}
              onCycle={() => cycleTheme('theme-cycle-drawer')}
              ariaLabel={themeLabel}
            />
            <button
              className="drawer-close"
              type="button"
              aria-label={t('close')}
              onClick={() => setDrawerOpen(false)}
            >
              <CloseOutlined aria-hidden />
            </button>
          </div>
        </div>
        <button
          type="button"
          className="sidebar-command-trigger"
          onClick={() => {
            setDrawerOpen(false);
            openCommandPalette();
          }}
          aria-label={t('commandPalette.title') || 'Command Palette (Ctrl + K)'}
          style={{ margin: '8px 12px 4px', width: 'calc(100% - 24px)' }}
        >
          <span style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
            <SearchOutlined aria-hidden className="sidebar-command-icon" />
            <span>{t('commandPalette.search') || 'Search...'}</span>
          </span>
          <span className="sidebar-command-kbd">
            <span className="kbd-cmd">{SHORTCUT_MODIFIER}</span>
            <span className="kbd-key">K</span>
          </span>
        </button>
        <Menu
          theme={currentTheme}
          mode="inline"
          selectedKeys={[selectedKey]}
          openKeys={openKeys}
          onOpenChange={(keys) => setOpenKeys(keys as string[])}
          className="drawer-menu drawer-nav"
          items={toMenuItems(navItems)}
          onClick={(info) => {
            onMenuClick(info);
            setDrawerOpen(false);
          }}
        />
        <div className="fh-quick-dock">
          {QUICK_ACTIONS.map((action) => {
            const Icon = action.icon;
            const active = pathname === action.path;
            const label = t(action.labelKey) || action.fallback;
            return (
              <button
                key={action.path}
                type="button"
                aria-label={label}
                className={`fh-quick-btn is-${action.variant}${active ? ' is-active' : ''}`}
                onClick={() => {
                  navigate(action.path);
                  setDrawerOpen(false);
                }}
              >
                <span className="fh-quick-icon">
                  <Icon aria-hidden />
                </span>
                <span className="fh-quick-label">{label}</span>
                <span className="fh-quick-badge">{action.badge}</span>
              </button>
            );
          })}
        </div>
        <Menu
          theme={currentTheme}
          mode="inline"
          selectedKeys={[selectedKey]}
          className="drawer-menu drawer-utility"
          items={toMenuItems(utilItems)}
          onClick={(info) => {
            onMenuClick(info);
            setDrawerOpen(false);
          }}
        />
        <div className="drawer-footer">
          <VersionBadge />
        </div>
      </Drawer>

      {!drawerOpen && (
        <button
          className="drawer-handle"
          type="button"
          aria-label={t('menu.openMenu')}
          onClick={() => setDrawerOpen(true)}
        >
          <MenuOutlined aria-hidden />
        </button>
      )}
    </div>
  );
}
