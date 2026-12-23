import { useCallback, useMemo } from 'react';
import { useToast } from '@/shared/hooks/useToast';
import { tidyStart } from './compose';
import { composeApi, peopleAsRecipients, recipientsOf } from './composeApi';
import { useCompose } from './composeStore';
import { type MailMessage } from './list';
import { fromChoices, isShared, mayAnswer } from './shared';
import { mailError, useMailBoxes } from './readApi';
import { useMailMe } from './api';
import { sanitizeHtml } from './sanitize';

export type Answer = 'reply' | 'all' | 'forward';

/**
 * Opens a new message, a reply, a reply to all or a forward of one. The server
 * starts each: who it goes to, the subject, and a body with the person's
 * signature below the new text and above the quote.
 */
export function useOpenCompose(box: string) {
  const toast = useToast();
  const loaded = useMailBoxes().data;
  const boxes = useMemo(() => loaded ?? [], [loaded]);
  const here = boxes.find((b) => b.id === box);
  const own = boxes.find((b) => !isShared(b));
  const me = useMailMe().data;
  const mine = useMemo(() => (me?.on === true ? me.addresses.map((a) => a.address) : []), [me]);

  const compose = useCallback(
    async (kind?: Answer, message?: MailMessage) => {
      // An answer is made in the box its message is in, and only with the right to. A new message is
      // the person's own, from their address or from a shared address they may reply as.
      if (kind && !mayAnswer(here)) return;
      const via = !kind && own ? own.id : box;
      try {
        const start = await composeApi.start(via, kind && message ? { message: message.id, mode: kind } : undefined);
        // An answer goes from the box its message is in, so it offers that box's addresses only; a new
        // message offers the person's own and every shared address they may reply as, and choosing one
        // moves the message to that box (ComposeHost).
        const options = kind
          ? start.fromOptions
          : fromChoices([...start.fromOptions, ...mine.filter((a) => !start.fromOptions.some((o) => o.toLowerCase() === a.toLowerCase()))], boxes);
        const asShared = isShared(here) && here?.role === 'reply' && here.address ? here.address : '';
        useCompose.getState().open({
          box: via,
          html: tidyStart(sanitizeHtml(start.html), start.signature),
          quoted: !!kind,
          signature: start.signature,
          from: asShared && options.some((a) => a.toLowerCase() === asShared.toLowerCase()) ? asShared : '',
          fromOptions: options,
          orgDomains: start.orgDomains,
          ...(start.maxAttachmentBytes > 0 ? { limit: start.maxAttachmentBytes } : {}),
          to: peopleAsRecipients(start.to),
          cc: peopleAsRecipients(start.cc),
          showCc: start.cc.length > 0,
          subject: start.subject,
          inReplyTo: start.inReplyTo,
          forwardOf: start.forwardOf,
          // A forward takes the original's attachments along; they are the message's own now.
          attachments: start.attachments.map((a) => ({ key: a.blobId, name: a.name, size: a.size, type: a.type, blobId: a.blobId, progress: 100, uploading: false })),
        });
      } catch (err) {
        toast.error(mailError(err, 'Could not start a new message.'));
      }
    },
    [box, toast, boxes, here, own, mine]
  );

  return { compose };
}

/** Opens a saved draft to go on with it; one already open is brought forward instead. */
export function openDraft(box: string, id: string): void {
  const store = useCompose.getState();
  const there = store.windows.find((w) => w.box === box && w.draftId === id);
  if (there) {
    store.patch(there.key, { minimized: false });
    return;
  }
  const key = store.open({ box, draftId: id, loading: true });
  composeApi
    .draft(box, id)
    .then((d) => {
      useCompose.getState().patch(key, {
        loading: false,
        draftId: d.id || id,
        from: d.from ?? '',
        to: recipientsOf(d.to),
        cc: recipientsOf(d.cc),
        bcc: recipientsOf(d.bcc),
        showCc: d.cc.length + d.bcc.length > 0,
        subject: d.subject,
        html: sanitizeHtml(d.html || ''),
        inReplyTo: d.inReplyTo,
        forwardOf: d.forwardOf,
        quoted: /<blockquote/i.test(d.html || ''),
        attachments: d.attachments.map((a) => ({ key: a.blobId, name: a.name, size: a.size, type: a.type, blobId: a.blobId, progress: 100, uploading: false })),
        links: d.links.length > 0 ? d.links : d.driveLinks.map((item) => ({ id: item, name: item, url: '' })),
        outside: d.outsideRecipients,
        // What is on screen is what is saved.
        rev: 0,
        savedRev: 0,
      });
    })
    .catch((err) => {
      useCompose.getState().patch(key, { loading: false, loadError: mailError(err, 'Could not open that draft.') });
    });
}
