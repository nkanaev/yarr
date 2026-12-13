import { useI18n } from "../i18n";
import type { Lang, TranslationKey } from "../i18n";
import Dropdown from "./Dropdown";
import Icon, { IconName } from "./Icon";
import Tooltip from "./Tooltip";
import type { AppSettings, Layout, Theme } from "../models/settings";

const THEMES: Theme[] = ["light", "sepia", "night", "system"];

const LANGUAGES: { code: Lang; name: string }[] = [
  { code: "en", name: "English" },
  { code: "de", name: "Deutsch" },
  { code: "es", name: "Español" },
  { code: "fr", name: "Français" },
  { code: "ja", name: "日本語" },
  { code: "pt", name: "Português" },
  { code: "ru", name: "Русский" },
  { code: "zh", name: "简体中文" },
];

const LAYOUTS: { code: Layout; name: TranslationKey; icon: IconName }[] = [
  { code: "3column", name: "layout_3column", icon: "col3" },
  { code: "2column", name: "layout_2column", icon: "col2" },
];

interface DropdownAppProps {
  settings: AppSettings;
  onShowShortcuts: () => void;
  requiresAuth: boolean;
  onLogout: () => void;
}

export default function DropdownApp({
  settings,
  onShowShortcuts,
  requiresAuth,
  onLogout,
}: DropdownAppProps) {
  const { t } = useI18n();

  return (
    <Dropdown
      toggleClass=""
      drop="start"
      title={t("settings_main")}
      button={<Icon name="anchor" />}>
      <div className="c-dropdown-header" role="heading" aria-level={2}>
        {t("theme")}
      </div>
      <div className="row text-center m-0">
        {THEMES.map(th => (
          <Tooltip key={th} label={th} className="col-3 px-0">
            <button
              type="button"
              className={`c-button-link theme-swatch w-100 px-0 rounded-0 theme-${th}`}
              aria-label={th}
              aria-pressed={settings.values.theme_name.value === th}
              onClick={e => {
                e.stopPropagation();
                settings.update({ theme_name: th });
              }}
            />
          </Tooltip>
        ))}
      </div>
      <div className="c-dropdown-divider" />
      <div className="c-dropdown-header" role="heading" aria-level={2}>
        {t("layout")}
      </div>
      <div className="d-flex">
        {LAYOUTS.map(layout => (
          <Tooltip key={layout.name} label={t(layout.name)} className="col-3 px-0 flex-fill theme-swatch">
            <button
              type="button"
              className={`c-dropdown-item flex-fill`}
              aria-label={layout.name}
              aria-pressed={settings.values.layout.value === layout.code}
              onClick={e => {
                e.stopPropagation();
                settings.update({ layout: layout.code });
              }}
            ><Icon className="me-1" name={layout.icon} /></button>
          </Tooltip>
        ))}
      </div>
      <div className="c-dropdown-divider" />
      <button
        type="button"
        className="c-dropdown-item w-100 text-start d-flex gap-1"
        onClick={onShowShortcuts}>
        <Icon className="me-1" name="help-circle" />
        {t("shortcuts")}
      </button>

      <div className="c-dropdown-divider" />
      <div className="c-dropdown-header" role="heading" aria-level={2} style={{ lineHeight: 1.2 }}>
        <span lang="en">A</span> / <span lang="ja">あ</span> / <span lang="zh">文</span>
      </div>
      <div className="container">
        <div className="row">
          {LANGUAGES.map(lang => (
            <Tooltip key={lang.code} label={lang.name} className="col-3 px-0">
              <button
                type="button"
                className="c-dropdown-item text-center w-100"
                aria-label={lang.name}
                aria-pressed={settings.values.language.value === lang.code}
                onClick={e => {
                  e.stopPropagation();
                  settings.update({ language: lang.code });
                }}>
                {lang.code}
              </button>
            </Tooltip>
          ))}
        </div>
      </div>

      {requiresAuth && (
        <>
          <div className="c-dropdown-divider" />
          <button
            type="button"
            className="c-dropdown-item w-100 text-start d-flex gap-1"
            onClick={onLogout}>
            <Icon className="me-1" name="log-out" />
            {t("log_out")}
          </button>
        </>
      )}
    </Dropdown>
  );
}
