/** The PhoneMail board's tip, shown once on a phone's first list with rows to swipe. */
export const SWIPE_TIP = 'Tip: swipe left to archive, right to mark read';
const KEY = 'mail.swipeTipSeen';

export function swipeTipDue(storage: Pick<Storage, 'getItem'> | null | undefined): boolean {
  try {
    return !!storage && storage.getItem(KEY) === null;
  } catch {
    return false;
  }
}

export function markSwipeTipSeen(storage: Pick<Storage, 'setItem'> | null | undefined): void {
  try {
    storage?.setItem(KEY, '1');
  } catch {
    // Blocked storage: it was not shown either.
  }
}
