import { useCallback } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useMailMe } from './api';
import {
  forwardSubject,
  quoteLine,
  replySubject,
  replyTargets,
  startingBody,
  textToHtml,
  type Reply,
} from './compose';
import { composeApi } from './composeApi';
import { useCompose } from './composeStore';
import { peopleOf, type MailMessage } from './list';
import { MAIL_KEYS, mailError, mailReadApi } from './readApi';
import { sanitizeHtml } from './sanitize';

/**
 * Opens a new message, a reply, a reply to all or a forward of one, or goes
 * on with a saved draft. The signature is the person's own, read when the
 * message opens, and sits below the new text and above the quote.
 */
export function useOpenCompose(box: string) {
  const client = useQueryClient();
  const me = useMailMe();
  const own = me.data?.on === true ? me.data.addresses.map((a) => a.address) : [];
  const main = me.data?.on === true ? (me.data.addresses.find((a) => a.kind === 'main')?.address ?? own[0] ?? '') : '';

  const signatureNow = useCallback(async () => {
    const prefs = await client.fetchQuery({ queryKey: MAIL_KEYS.prefs, queryFn: mailReadApi.prefs, staleTime: 60_000 }).catch(() => null);
    return prefs?.signature ?? '';
  }, [client]);

  /** A message of nothing, or a reply to / forward of `message`. */
  const compose = useCallback(
    async (kind?: Reply, message?: MailMessage) => {
      const signature = await signatureNow();
      const open = useCompose.getState().open;
      if (!kind || !message) {
        return open({ box, signature, html: startingBody({ signature }), from: '' });
      }
      const sender = peopleOf(message.from)[0];
      const original = sanitizeHtml(message.html?.trim() ? message.html : textToHtml(message.text ?? ''));
      const { to, cc } = replyTargets(message, kind, own);
      const subject = message.subject ?? '';
      return open({
        box,
        signature,
        html: startingBody({ signature, quote: { line: quoteLine(message.date, sender), html: original } }),
        quoted: true,
        to,
        cc,
        showCc: cc.length > 0,
        subject: kind === 'forward' ? forwardSubject(subject) : replySubject(subject),
        // The message being answered; the server threads the answer by it.
        inReplyTo: kind === 'forward' ? undefined : message.id,
        forwardOf: kind === 'forward' ? message.id : undefined,
        forwarded: kind === 'forward' ? (message.attachments ?? []).map((a) => ({ name: a.name, size: a.size })) : [],
      });
    },
    // `own` is rebuilt on each render from the same data.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [box, signatureNow, me.data]
  );

  return { compose, own, main };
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
        to: d.to.map((p) => ({ address: p.address, name: p.name })),
        cc: d.cc.map((p) => ({ address: p.address, name: p.name })),
        bcc: d.bcc.map((p) => ({ address: p.address, name: p.name })),
        showCc: d.cc.length + d.bcc.length > 0,
        subject: d.subject,
        html: sanitizeHtml(d.html || ''),
        inReplyTo: d.inReplyTo,
        forwardOf: d.forwardOf,
        quoted: /<blockquote/i.test(d.html || ''),
        attachments: d.attachments.map((a) => ({ key: a.blobId, name: a.name, size: a.size, blobId: a.blobId, type: a.type, progress: 100, uploading: false })),
        links: d.links.map((l) => ({ itemId: l.id, name: l.name })),
        // What is on screen is what is saved.
        rev: 0,
        savedRev: 0,
      });
    })
    .catch((err) => {
      useCompose.getState().patch(key, { loading: false, loadError: mailError(err, 'Could not open that draft.') });
    });
}
