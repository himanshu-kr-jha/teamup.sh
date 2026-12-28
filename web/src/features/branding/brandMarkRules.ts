/**
 * Whether the organization's name is written beside its logo. A logo about
 * twice as wide as it is tall or wider is a wordmark that already carries the
 * name: writing it again crowded the phone's header and was cut short in the
 * sidebar. Until the logo has loaded its shape is unknown, and the name is
 * written.
 */
export function nameBesideLogo(aspect: number | undefined): boolean {
  if (aspect === undefined || !Number.isFinite(aspect) || aspect <= 0) return true;
  return aspect < 2;
}
