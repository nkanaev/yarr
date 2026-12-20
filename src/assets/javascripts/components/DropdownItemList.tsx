import type { Feed, Folder } from "../api-types";
import { useI18n } from "../i18n";
import Dropdown from "./Dropdown";
import Icon from "./Icon";

interface DropdownItemListFeedProps {
  type: "feed";
  feed: Feed;
  folders: Folder[];
  onRename: (feed: Feed) => void;
  onUpdateLink: (feed: Feed) => void;
  onMove: (feed: Feed, folderId: number | null) => void;
  onMoveToNewFolder: (feed: Feed) => void;
  onDelete: (feed: Feed) => void;
}

interface DropdownItemListFolderProps {
  type: "folder";
  folder: Folder;
  onRename: (folder: Folder) => void;
  onDelete: (folder: Folder) => void;
}

type DropdownItemListProps = DropdownItemListFeedProps | DropdownItemListFolderProps;

export default function DropdownItemList(props: DropdownItemListProps) {
  const { t } = useI18n();
  const feed = props.type === "feed" ? props.feed : null;
  const folder = props.type === "folder" ? props.folder : null;
  const selectedFolder =
    props.type === "feed" ? props.folders.find(f => f.id === props.feed.folder_id) : null;

  return (
    <Dropdown
      toggleClass="c-button-link px-2"
      drop="end"
      title={t("settings_selected")}
      button={<Icon name="more-horizontal" />}>
      <div className="c-dropdown-header text-break line-clamp-1" role="heading" aria-level={2}>
        {feed?.title ?? folder?.title}
      </div>
      {feed && (
        <>
          {feed.link && (
            <a
              className="c-dropdown-item text-start text-decoration-none d-flex gap-1"
              href={feed.link}
              rel="noopener noreferrer"
              target="_blank"
              referrerPolicy="no-referrer">
              <Icon className="me-1" name="globe" />
              {t("website")}
            </a>
          )}
          {feed.feed_link && (
            <a
              className="c-dropdown-item text-start text-decoration-none d-flex gap-1"
              href={feed.feed_link}
              rel="noopener noreferrer"
              target="_blank"
              referrerPolicy="no-referrer">
              <Icon className="me-1" name="rss" />
              {t("feed_link")}
            </a>
          )}
          {(feed.link || feed.feed_link) && <div className="c-dropdown-divider" />}
        </>
      )}
      <button
        type="button"
        className="c-dropdown-item w-100 text-start d-flex gap-1"
        onClick={() => {
          if (props.type === "feed") props.onRename(props.feed);
          else props.onRename(props.folder);
        }}>
        <Icon className="me-1" name="edit" />
        {t("rename")}
      </button>
      {props.type === "feed" && (
        <>
          {props.feed.feed_link && (
            <button
              type="button"
              className="c-dropdown-item w-100 text-start d-flex gap-1"
              onClick={() => props.onUpdateLink(props.feed)}>
              <Icon className="me-1" name="edit" />
              {t("change_link")}
            </button>
          )}
          <div className="c-dropdown-divider" />
          <div className="c-dropdown-header" role="heading" aria-level={2}>
            {t("move_to")}
          </div>
          <div className="c-dropdown-item c-dropdown-select d-flex align-items-center gap-1">
            <Icon className="me-1 flex-shrink-0" name="folder" />
            <span className="flex-grow-1 text-break line-clamp-1">
              {selectedFolder?.title ?? "──"}
            </span>
            <Icon className="flex-shrink-0" name="chevron-down" />
            <select
              value={props.feed.folder_id === null ? "" : props.feed.folder_id}
              onChange={e => {
                const v = (e.target as HTMLSelectElement).value;
                props.onMove(props.feed, v === "" ? null : Number(v));
              }}>
              <option value="">──</option>
              {props.folders.map(f => (
                <option key={f.id} value={f.id}>
                  {f.title}
                </option>
              ))}
            </select>
          </div>
          <button
            type="button"
            className="c-dropdown-item w-100 text-start opacity-75 d-flex gap-1"
            onClick={() => props.onMoveToNewFolder(props.feed)}>
            <Icon className="me-1" name="folder-plus" />
            {t("new_folder")}
          </button>
        </>
      )}
      <div className="c-dropdown-divider" />
      <button
        type="button"
        className="c-dropdown-item is-danger w-100 text-start text-danger d-flex gap-1"
        onClick={() => {
          if (props.type === "feed") props.onDelete(props.feed);
          else props.onDelete(props.folder);
        }}>
        <Icon className="me-1" name="trash" />
        {t("delete")}
      </button>
    </Dropdown>
  );
}
