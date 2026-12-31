/**
 * Files that can do something to the computer that opens them. They are not
 * blocked: anybody may send one, and anybody may download one, but only after
 * being told what it is and saying yes. This is the one list of them; every
 * place a file can be downloaded asks it.
 */

interface RiskyKind {
  /** What one of them is: "a program". */
  one: string;
  /** What they are, to start a sentence: "Programs". */
  many: string;
}

const PROGRAM: RiskyKind = { one: 'a program', many: 'Programs' };
const SCRIPT: RiskyKind = { one: 'a script', many: 'Scripts' };
const INSTALLER: RiskyKind = { one: 'an installer', many: 'Installers' };
const DISK_IMAGE: RiskyKind = { one: 'a disk image', many: 'Disk images' };
const SHORTCUT: RiskyKind = { one: 'a shortcut', many: 'Shortcuts' };
const SETTINGS: RiskyKind = { one: 'a system settings file', many: 'System settings files' };
const MACROS: RiskyKind = { one: 'a document with macros', many: 'Documents with macros' };

/** Every risky extension, by what it is. */
export const RISKY_EXTENSIONS: Readonly<Record<string, RiskyKind>> = {
  // Programs and the libraries and panels they load.
  exe: PROGRAM,
  com: PROGRAM,
  scr: PROGRAM,
  pif: PROGRAM,
  cpl: PROGRAM,
  dll: PROGRAM,
  sys: PROGRAM,
  msc: PROGRAM,
  jar: PROGRAM,
  apk: PROGRAM,
  app: PROGRAM,
  appimage: PROGRAM,
  hta: PROGRAM,
  // Scripts.
  bat: SCRIPT,
  cmd: SCRIPT,
  ps1: SCRIPT,
  psm1: SCRIPT,
  vbs: SCRIPT,
  vbe: SCRIPT,
  js: SCRIPT,
  jse: SCRIPT,
  wsf: SCRIPT,
  wsh: SCRIPT,
  sh: SCRIPT,
  bash: SCRIPT,
  command: SCRIPT,
  // Installers.
  msi: INSTALLER,
  pkg: INSTALLER,
  deb: INSTALLER,
  rpm: INSTALLER,
  // Disk images, which open as a drive full of whatever they hold.
  dmg: DISK_IMAGE,
  iso: DISK_IMAGE,
  // Others that run something or change the system.
  lnk: SHORTCUT,
  reg: SETTINGS,
  // Office documents that carry macros.
  xlsm: MACROS,
  docm: MACROS,
  pptm: MACROS,
};

/** What a risky file is, or null for a file that is not. */
export function riskyKind(filename: string): RiskyKind | null {
  // Windows drops trailing dots and spaces when it saves a file, so
  // "setup.exe. " is saved as setup.exe.
  const name = filename.replace(/[.\s]+$/, '');
  const dot = name.lastIndexOf('.');
  if (dot < 0) return null;
  const ext = name.slice(dot + 1).toLowerCase();
  return Object.prototype.hasOwnProperty.call(RISKY_EXTENSIONS, ext) ? RISKY_EXTENSIONS[ext] : null;
}

/** Whether downloading `filename` asks first. */
export function isRisky(filename: string): boolean {
  return riskyKind(filename) !== null;
}

/**
 * What the warning says before a risky file downloads, or null for a file that
 * is not. `from` is who sent or shared it, when that is known, or `false` for
 * a file of the person's own, who is not told to trust themselves. Their own
 * file still asks: one handed over by somebody who left is theirs too.
 */
export function riskyWarning(filename: string, from?: string | null | false): string | null {
  const kind = riskyKind(filename);
  if (!kind) return null;
  if (from === false) return `${filename} is ${kind.one}. ${kind.many} can harm your computer. Only open it if you know where it came from.`;
  const who = from?.trim() ? from.trim() : 'whoever sent it';
  return `${filename} is ${kind.one}. ${kind.many} can harm your computer. Only open it if you trust ${who} and expected this file.`;
}

/**
 * What the virus scanner said of a stored file (its scan mark): clean,
 * too_large (not sent to the scanner for its size), off (stored while the
 * server had no scanner), or null for a file from before scanning began.
 */
export type ScanMark = 'clean' | 'too_large' | 'off' | null;

/**
 * The sentence said above a file's Download when it was not checked for
 * viruses, or null when it was, or is from before scanning began (owner
 * decision 1 of 31 December 2026 marks only the files TeamUp did not send to
 * the scanner).
 */
export function unscannedWarning(scan: ScanMark | undefined): string | null {
  if (scan === 'too_large') return 'This file was too large to check for viruses.';
  if (scan === 'off') return 'This file was not checked for viruses.';
  return null;
}
