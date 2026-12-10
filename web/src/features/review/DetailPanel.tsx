import {journalDisplay} from "./journalAliases";
import { Button } from "@heroui/react";

import { feedbackLabel, paperDate, paperLinkHref } from "../../app/utils";
import type { Paper } from "../../shared/types";

function abstractHtmlForDisplay(paper: Paper): string {
  const images = new Set((paper.abstract_images ?? []).map((image) => image.src));
  return (paper.abstract_html ?? "").replace(
    /(<img\b[^>]*\bsrc=["'])([^"']+)(["'][^>]*>)/gi,
    (match, prefix: string, src: string, suffix: string) => {
      if (!images.has(src)) {
        return match;
      }
      return `${prefix}/api/papers/${paper.id}/abstract-image?src=${encodeURIComponent(src)}${suffix}`;
    },
  );
}

export function DetailPanel({
  isUnread,
  markReadBusy,
  actionsLoading,
  onMarkRead,
  onMarkWrong,
  onSave,
  paper,
}: {
  isUnread: boolean;
  markReadBusy: boolean;
  actionsLoading: boolean;
  onMarkRead: () => void;
  onMarkWrong: () => void;
  onSave: () => void;
  paper: Paper | null;
}) {
  if (!paper) {
    return (
      <aside className="flex h-full min-h-0 flex-col overflow-hidden rounded-lg border border-(--line) bg-(--paper-accent) p-5 text-sm text-muted">
        No paper selected.
      </aside>
    );
  }
  const feedbackText = feedbackLabel(paper);
  const linkHref = paperLinkHref(paper);
  const zoteroSaved = paper.zotero_status?.saved ?? false;
  const hasAbstractHtml = Boolean(paper.abstract_html);
  const abstractHtml = hasAbstractHtml ? abstractHtmlForDisplay(paper) : "";
  const authors = paper.authors ?? [];

  return (
    <aside className="h-full space-y-5 overflow-auto wrap-break-word rounded-lg border border-(--line) bg-(--paper-accent) p-5">

      <div className="grid grid-cols-2 gap-2">
        {linkHref && (
          <Button fullWidth size="sm" variant="primary" onPress={() => window.open(linkHref, "_blank")}>
            Open article
          </Button>
        )}
        <Button
          fullWidth
          size="sm"
          isDisabled={markReadBusy || actionsLoading}
          variant="outline"
          onPress={onMarkRead}
        >
          {markReadBusy ? "Updating..." : isUnread ? "Mark as read" : "Mark as unread"}
        </Button>
        <Button fullWidth size="sm" variant="outline" isDisabled={actionsLoading} onPress={onSave}>
          {zoteroSaved ? "Saved" : "Save to Zotero"}
        </Button>
        <Button
          fullWidth
          size="sm"
          variant={feedbackText ? "danger-soft" : "outline"}
          onPress={onMarkWrong}
          isDisabled={actionsLoading}
        >
          Mark wrong
        </Button>
      </div>

      <div className="space-y-3">
        <h2 className="text-xl font-semibold leading-7 text-(--ink)">{paper.title}</h2>
        {paper.classification.translated_title_zh ? <p className="text-lg leading-7 text-(--subtle-ink)">{paper.classification.translated_title_zh}</p> : null}
        <p className="text-base leading-6 text-muted">{journalDisplay(paper)}</p>
        <p className="text-sm leading-6 text-muted">{paperDate(paper)}</p>
      </div>


      <section className="space-y-2">
        <h3 className="text-xs font-semibold uppercase tracking-[0.12em] text-muted">
          Authors {authors.length > 0 ? `(${authors.length})` : ""}
        </h3>
        <p className="text-sm leading-6 text-(--body)">
          {authors.length > 0 ? authors.join(", ") : "Authors unavailable"}
        </p>
      </section>

      {paper.feedback_status?.note ? (
        <section className="space-y-2">
          <h3 className="text-xs font-semibold uppercase tracking-[0.12em] text-muted">
            Feedback note
          </h3>
          <p className="text-sm leading-6 text-(--body)">{paper.feedback_status.note}</p>
        </section>
      ) : null}

      <section className="space-y-2">
        <h3 className="text-xs font-semibold uppercase tracking-[0.12em] text-muted">
          Abstract
        </h3>
        {hasAbstractHtml ? (
          <div
            className="text-sm leading-6 text-(--body) [&_img]:max-w-full [&_img]:h-auto [&_a]:text-(--accent) [&_a]:underline [&_p+*]:mt-3 [&_ul]:list-disc [&_ul]:pl-5 [&_ol]:list-decimal [&_ol]:pl-5"
            dangerouslySetInnerHTML={{ __html: abstractHtml }}
          />
        ) : paper.abstract ? (
          <p className="text-sm leading-6 text-(--body)">
            {paper.abstract}
          </p>
        ) : (
          <p className="text-sm text-muted">No abstract is available for this paper.</p>
        )}
      </section>

      {paper.zotero_status?.last_error ? (
        <div className="rounded-md border border-(--danger-line) bg-(--danger-bg) p-3 text-sm text-(--danger-ink)">
          {paper.zotero_status.last_error}
        </div>
      ) : null}
    </aside>
  );
}
