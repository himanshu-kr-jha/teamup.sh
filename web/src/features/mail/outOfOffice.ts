/**
 * The automatic reply in Settings, Mail (.scratch/mail/spec.md, section 6):
 * its shape as GET/PUT /mail/me/out-of-office has it, and what makes one
 * unfit to save. Pure: no React, no requests.
 */

/** The automatic reply. Dates are days, YYYY-MM-DD. */
export interface OutOfOffice {
  on: boolean;
  /** Who made it: the person, or their approved leave. Null while there has never been one. */
  source: 'manual' | 'leave' | null;
  startsOn: string;
  endsOn: string;
  subject: string;
  body: string;
}

/** The longest an automatic reply's subject may be; the server holds the same number. */
export const OOO_SUBJECT_MAX = 200;

/** The longest an automatic reply's message may be. */
export const OOO_BODY_MAX = 5000;

/** What the form starts with for somebody who has never had an automatic reply: today alone, ready to be written. */
export function emptyOutOfOffice(today: string): OutOfOffice {
  return { on: false, source: null, startsOn: today, endsOn: today, subject: '', body: '' };
}

/** Today as a day, in the person's own time zone. */
export function todayAsDay(now: Date = new Date()): string {
  const m = String(now.getMonth() + 1).padStart(2, '0');
  const d = String(now.getDate()).padStart(2, '0');
  return `${now.getFullYear()}-${m}-${d}`;
}

/**
 * Why an automatic reply cannot be saved, or '' when it can. Checked only
 * while it is on: a reply that is off keeps whatever was written.
 */
export function outOfOfficeProblem(o: Pick<OutOfOffice, 'on' | 'startsOn' | 'endsOn' | 'subject' | 'body'>): string {
  if (!o.on) return '';
  if (!o.startsOn) return 'Choose the first day.';
  if (!o.endsOn) return 'Choose the last day.';
  if (o.endsOn < o.startsOn) return 'The last day cannot be before the first.';
  if (!o.subject.trim()) return 'Write a subject.';
  if ([...o.subject].length > OOO_SUBJECT_MAX) return `Keep the subject to ${OOO_SUBJECT_MAX} characters.`;
  if (!o.body.trim()) return 'Write the message people get.';
  if ([...o.body].length > OOO_BODY_MAX) return `Keep the message to ${OOO_BODY_MAX} characters.`;
  return '';
}

/** Which field a problem is about, so the form can mark it. */
export function problemField(problem: string): 'from' | 'until' | 'subject' | 'message' | null {
  if (!problem) return null;
  if (problem.includes('first day')) return 'from';
  if (problem.includes('last day')) return 'until';
  if (problem.includes('subject')) return 'subject';
  if (problem.includes('message')) return 'message';
  return null;
}

/** Whether what is on the form differs from what the server holds. */
export function outOfOfficeChanged(a: OutOfOffice, b: OutOfOffice): boolean {
  return (
    a.on !== b.on ||
    a.startsOn !== b.startsOn ||
    a.endsOn !== b.endsOn ||
    a.subject.trim() !== b.subject.trim() ||
    a.body.trim() !== b.body.trim()
  );
}
