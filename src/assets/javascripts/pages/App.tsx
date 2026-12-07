import { useEffect, useRef, useCallback } from "preact/hooks";
import { useSignal, useModel } from "@preact/signals";
import { useI18n } from "../i18n";
import type { TranslationKey } from "../i18n";
import Modal from "../components/Modal";
import Shortcuts from "../components/Shortcuts";
import Icon from "../components/Icon";
import ToastContainer, { showToast } from "../components/Toast";
import ColumnItemView from "../components/ColumnItemView";
import type { ColumnItemViewHandle } from "../components/ColumnItemView";
import ColumnItemList from "../components/ColumnItemList";
import ColumnFeedList from "../components/ColumnFeedList";
import type { ColumnFeedListHandle } from "../components/ColumnFeedList";
import { setupKeybindings, KeyActions } from "../key";
import { SettingsModel } from "../models/settings";
import type { Theme } from "../models/settings";
import { RegistryModel } from "../models/registry";
import { ItemListModel } from "../models/itemlist";

const THEME_COLORS: Record<string, string> = {
  night: "#0e0e0e",
  sepia: "#f4f0e5",
  light: "#fff",
};

const TITLE = document.title;

export default function App() {
  const { setLang } = useI18n();
  const appSettings = window.app?.settings || {};

  // Status & modal
  const showModal = useSignal<"" | "shortcuts">("");

  // Element refs
  const feedListRef = useRef<ColumnFeedListHandle>(null);
  const itemViewRef = useRef<ColumnItemViewHandle>(null);

  const showErrorToast = (err: Error, key: TranslationKey) =>
    showToast({ title: key, description: err }, { level: "fail" });

  const settings = useModel(() => new SettingsModel(appSettings, showErrorToast));
  const registry = useModel(() => new RegistryModel(showErrorToast));
  const itemList = useModel(() => new ItemListModel(settings, registry, showErrorToast));
  const itemModel = itemList.item;

  // Theme meta tag
  const updateMetaTheme = useCallback((themeName: Theme) => {
    let active = themeName;
    if (active === "system") {
      const dark = window.matchMedia?.("(prefers-color-scheme: dark)")?.matches;
      active = dark ? "night" : "light";
    }
    const metaTag: HTMLMetaElement | null = document.querySelector("meta[name='theme-color']");
    if (metaTag) metaTag.content = THEME_COLORS[active] || "";
    document.documentElement.dataset.theme = themeName;
  }, []);

  useEffect(() => {
    updateMetaTheme(settings.values.theme_name.value);
    const mql = window.matchMedia?.("(prefers-color-scheme: dark)");
    const handler = () => updateMetaTheme(settings.values.theme_name.value);
    mql?.addEventListener("change", handler);
    return () => mql?.removeEventListener("change", handler);
  }, [settings.values.theme_name.value, updateMetaTheme]);

  useEffect(() => {
    setLang(settings.values.language.value);
  }, [settings.values.language.value, setLang]);

  // Keep document title in sync with unread count
  useEffect(() => {
    const unread = registry.stats.value.total.unread;
    document.title = TITLE + (unread ? ` (${unread})` : "");
  }, [registry.stats.value.total.unread]);

  // Refresh feeds & stats
  useEffect(() => {
    registry.refreshStats();
    registry.refresh();
  }, [registry]);

  // Keybindings
  const keyActionsRef = useRef<KeyActions>({} as KeyActions);
  keyActionsRef.current = {
    enabled: () => showModal.value === "",
    openItemLink: () => {
      const link = itemModel.details.value?.link;
      if (link) window.open(link, "_blank", "noopener,noreferrer");
    },
    toggleReadability: () => itemViewRef.current?.toggleReadability(),
    toggleItemRead: () => {
      const item = itemModel.details.value;
      if (item) itemModel.toggle(item, "unread");
    },
    markAllRead: () => settings.values.filter.value === "unread" && itemList.markAllRead(),
    toggleItemStarred: () => {
      const item = itemModel.details.value;
      if (item) itemModel.toggle(item, "starred");
    },
    nextItem: () => itemList.navigate(+1),
    prevItem: () => itemList.navigate(-1),
    nextFeed: () => feedListRef.current?.navigate(+1),
    prevFeed: () => feedListRef.current?.navigate(-1),
    closeItem: () => (itemList.selectedId.value = null),
    showShortcuts: () => (showModal.value = "shortcuts"),
    showAll: () => settings.update({ filter: "" }),
    showUnread: () => settings.update({ filter: "unread" }),
    showStarred: () => settings.update({ filter: "starred" }),
  };

  useEffect(() => setupKeybindings(keyActionsRef), []);

  const layout = settings.values.layout.value;
  const isTwoColumn = layout === "2column";
  const feedSelected = settings.values.feed.value !== null;
  const itemSelected = itemList.selectedId.value !== null;
  // 2-column expands the item inline, so it never enters the item view.
  const view = !isTwoColumn && itemSelected ? "item" : feedSelected ? "itemlist" : "feedlist";

  return (
    <div className="d-flex" data-layout={layout} data-active={view}>
      <ColumnFeedList
        settings={settings}
        registry={registry}
        selectedFeedId={itemModel.selectedFeedId}
        requiresAuth={Boolean(window.app?.requiresAuth)}
        handleRef={feedListRef}
        onShowShortcuts={() => (showModal.value = "shortcuts")}
      />
      <ColumnItemList settings={settings} registry={registry} itemList={itemList} />
      <ColumnItemView
        settings={settings}
        registry={registry}
        itemList={itemList}
        handleRef={itemViewRef}
        show={isTwoColumn ? "none" : "full"}
      />
      <Modal open={showModal.value !== ""} onHide={() => (showModal.value = "")}>
        <button
          type="button"
          className="c-button-link outline-none position-absolute top-0 end-0 p-2 m-2"
          style={{ lineHeight: 1 }}
          onClick={() => (showModal.value = "")}>
          <Icon name="x" />
        </button>
        {showModal.value === "shortcuts" && <Shortcuts />}
      </Modal>
      <ToastContainer />
    </div>
  );
}
