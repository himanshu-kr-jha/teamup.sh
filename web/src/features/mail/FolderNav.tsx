import { useId } from 'react';
import { NavLink } from 'react-router-dom';
import { Archive, FileText, Inbox, MailX, PenLine, Send, Trash2, type LucideIcon } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { shortcutHint } from '@/shared/shortcuts/catalogue';
import { cn } from '@/shared/utils/cn';
import { badgeText } from '@/features/chat/useUnreadChats';
import { FOLDER_LABEL, FOLDER_ROLES, mailHref, type FolderRole } from './list';
import type { MailFolder } from './readApi';

const ICONS: Record<FolderRole, LucideIcon> = {
  inbox: Inbox,
  sent: Send,
  drafts: FileText,
  archive: Archive,
  junk: MailX,
  trash: Trash2,
};

function FolderLink({ box, role, folder, q }: { box: string; role: FolderRole; folder?: MailFolder; q: string }) {
  const Icon = ICONS[role];
  const id = useId();
  // Spam never counts as unread; Drafts and the rest show no number either.
  const unread = role === 'inbox' ? (folder?.unread ?? 0) : 0;
  return (
    <NavLink
      to={mailHref(box, role, undefined, q)}
      aria-label={FOLDER_LABEL[role]}
      aria-describedby={unread > 0 ? id : undefined}
      className={({ isActive }) =>
        cn(
          'flex shrink-0 items-center gap-2 rounded-full border px-3 py-1.5 text-sm font-medium transition-colors lg:w-full lg:rounded-lg lg:border-transparent lg:py-2',
          isActive
            ? 'border-primary/30 bg-primary/10 text-primary lg:bg-primary lg:text-primary-foreground'
            : 'border-border text-muted-foreground hover:bg-accent hover:text-accent-foreground lg:border-transparent'
        )
      }
    >
      <Icon className="h-4 w-4 shrink-0" aria-hidden="true" />
      <span className="lg:flex-1">{FOLDER_LABEL[role]}</span>
      {unread > 0 && (
        <>
          <span className="rounded-full bg-primary/15 px-1.5 text-xs font-semibold tabular-nums lg:bg-transparent" aria-hidden="true">
            {badgeText(unread)}
          </span>
          <span id={id} className="sr-only">
            {unread} unread
          </span>
        </>
      )}
    </NavLink>
  );
}

/**
 * The six folders: a row of chips under the header on a phone, a column on
 * the left of a laptop. One element for both, so there is never a second
 * "Inbox" for a screen reader to find.
 */
export function FolderNav({ box, folders, q, onCompose }: { box: string; folders: MailFolder[] | undefined; q: string; onCompose: () => void }) {
  return (
    <nav
      aria-label="Mail folders"
      className="flex shrink-0 items-center gap-2 overflow-x-auto border-b border-border px-3 py-2 [scrollbar-width:none] lg:w-44 lg:flex-col lg:items-stretch 2xl:w-56 lg:gap-1 lg:overflow-y-auto lg:border-b-0 lg:border-r lg:p-3"
    >
      {/* On a laptop Compose tops the column; on a phone it floats over the list (MailPage). */}
      <Button type="button" className="mb-2 hidden w-full justify-start gap-2 lg:flex" onClick={onCompose} {...shortcutHint('mail.compose', 'Compose')}>
        <PenLine className="h-4 w-4" aria-hidden="true" />
        Compose
      </Button>
      {FOLDER_ROLES.map((role) => (
        <FolderLink key={role} box={box} role={role} folder={folders?.find((f) => f.role === role)} q={q} />
      ))}
    </nav>
  );
}
