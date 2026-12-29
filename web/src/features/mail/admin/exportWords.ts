/** The words and checks of the administrator's export card (spec section 10, "Export"). */

/** The shortest reason the server takes. */
export const EXPORT_REASON_MIN = 10;

/** What the confirm dialog says before an export of other people's mail is asked for. */
export function exportConfirmSentence(names: string[], everyMailbox: boolean): string {
  if (everyMailbox) {
    return 'Exporting every mailbox is recorded permanently with your reason, once for each mailbox. Nobody is told.';
  }
  if (names.length === 1) {
    return `Exporting ${names[0]}’s mail is recorded permanently with your reason. ${names[0]} is not told.`;
  }
  const list = names.length > 1 ? `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}` : 'this person';
  return `Exporting the mail of ${list} is recorded permanently with your reason. They are not told.`;
}

/** Why the form cannot be sent yet, or an empty string when it can. */
export function exportProblem(chosen: number, reason: string, everyMailbox: boolean): string {
  if (!everyMailbox && chosen === 0) return 'Choose at least one mailbox.';
  if (reason.trim().length < EXPORT_REASON_MIN) return `Say why in at least ${EXPORT_REASON_MIN} characters; the reason is recorded permanently.`;
  return '';
}

/** One export in the trail, as "Mia exported Ravi Kumar's mail". */
export function trailTitle(e: { actorName: string; people: string[]; kind: string }): { actor: string; verb: string; what: string } {
  if (e.kind === 'all') return { actor: e.actorName, verb: 'exported', what: `every mailbox (${e.people.length})` };
  const who = e.people.length === 1 ? `${e.people[0]}’s mail` : `the mail of ${e.people.length} people`;
  return { actor: e.actorName, verb: 'exported', what: who };
}

/** The leaving checklist the owner sees (spec section 10), with the export step ticked once it is done. */
export function leavingSteps(exported: boolean): { text: string; done: boolean }[] {
  return [
    { text: 'Set up mailboxes at the new provider and make the move there as their guide says; keep TeamUp Mail on through it.', done: false },
    { text: 'Export every mailbox, or let the new provider copy over IMAP with an app password for each person.', done: exported },
    {
      text: 'Lower the MX record’s TTL, switch MX away, wait the old TTL plus a day, then export again so mail that arrived during the switch goes too.',
      done: false,
    },
    { text: 'Turn mailboxes off only after the new provider has everything; turning off is refused while a mailbox holds mail.', done: false },
  ];
}
