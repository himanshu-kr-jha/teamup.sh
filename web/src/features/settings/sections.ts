import type { LucideIcon } from 'lucide-react';
import {
  Activity,
  AtSign,
  Bell,
  CalendarDays,
  FolderGit2,
  HardDrive,
  HeartPulse,
  Image,
  KeyRound,
  Mail,
  NotebookPen,
  Palette,
  Plug,
  Radio,
  Shield,
  Tag,
  User,
  Users,
  UsersRound,
  Video,
} from 'lucide-react';

/** Which of the two pages a section lives on: your own Settings, or the Organization's. */
export type SettingsPageId = 'settings' | 'organization';

/** What the person looking may see; each flag opens one or more sections. */
export interface SettingsAccess {
  /** Has a TeamUp Mail mailbox, so Mail shows under their account. */
  mailbox: boolean;
  /** May open the Organization page at all (an administrator, or somebody who runs a team). */
  organization: boolean;
  settings: boolean;
  members: boolean;
  leave: boolean;
  storage: boolean;
  /** Runs Mail for the organization, on a server that has it. */
  mail: boolean;
  notes: boolean;
  feeds: boolean;
  apiKeys: boolean;
}

export interface SettingsSection {
  page: SettingsPageId;
  /** The ?tab= of today's addresses, kept so old links and bookmarks still land. */
  tab: string;
  label: string;
  /** One line under the title, saying what the section is for. */
  description: string;
  icon: LucideIcon;
  to: string;
}

export interface SettingsGroup {
  /** Empty for the last, unnamed group. */
  label: string;
  items: SettingsSection[];
}

const section = (
  page: SettingsPageId,
  tab: string,
  label: string,
  icon: LucideIcon,
  description: string
): SettingsSection => ({ page, tab, label, icon, description, to: `/${page}?tab=${tab}` });

/**
 * The grouped list on the left of Settings and Organization, in the order the
 * revamp drew it. Only what the person may open is listed, and a group with
 * nothing in it is left out.
 */
export function settingsGroups(may: SettingsAccess): SettingsGroup[] {
  type Rest = [tab: string, label: string, icon: LucideIcon, description: string];
  const mine = (show: boolean, ...rest: Rest) => (show ? [section('settings', ...rest)] : []);
  const org = (show: boolean, ...rest: Rest) => (may.organization && show ? [section('organization', ...rest)] : []);

  const groups: SettingsGroup[] = [
    {
      label: 'Your account',
      items: [
        ...mine(true, 'profile', 'Profile', User, 'Your name, picture, company role and how you sign in.'),
        ...mine(true, 'notifications', 'Notifications', Bell, 'What reaches you, and where.'),
        ...mine(true, 'security', 'Security', Shield, 'Your password and the devices you are signed in on.'),
        ...mine(true, 'appearance', 'Appearance', Palette, 'Theme, density, writing and keyboard shortcuts. Changes act at once.'),
        ...mine(true, 'storage', 'Storage', HardDrive, 'How much of your Drive space is used.'),
        ...mine(may.mailbox, 'mail', 'Mail', Mail, 'Your address, signature, automatic reply and mail apps.'),
        ...mine(true, 'api-keys', 'API keys', KeyRound, 'Keys that let your own tools and AI agents work as you.'),
      ],
    },
    {
      label: 'People',
      items: [
        ...org(true, 'members', 'Members', Users, 'Everyone in your organization, their roles and teams.'),
        ...org(true, 'roles', 'Roles', Tag, 'What each role lets people do.'),
        ...org(true, 'teams', 'Teams', UsersRound, 'Teams, who is in them and who runs them.'),
      ],
    },
    {
      label: 'Work',
      items: [
        ...org(true, 'projects', 'Projects', FolderGit2, 'Projects, their code and who may open them.'),
        ...org(may.members || may.settings || may.leave, 'leave', 'Leave and holidays', CalendarDays, 'Leave types, allowances and the holidays everyone has.'),
        ...org(may.settings, 'calls', 'Calls', Video, 'Whether calls may be recorded, and for how long recordings are kept.'),
        ...org(may.notes, 'notes', 'Meeting notes', NotebookPen, 'The note taker that writes up calls.'),
      ],
    },
    {
      label: 'Workspace',
      items: [
        ...org(may.settings, 'appearance', 'Appearance and logo', Image, 'Your organization’s name, logo and colour, and the pictures behind people in calls.'),
        ...org(may.settings, 'email', 'Email', AtSign, 'The server that sends invitations and notices.'),
        ...org(may.storage, 'storage', 'Storage for everyone', HardDrive, 'How much Drive space people and teams get.'),
        ...org(may.mail, 'mail', 'Mail for everyone', Mail, 'Domains, mailboxes, shared inboxes and access.'),
      ],
    },
    {
      label: 'Developers',
      items: [
        ...org(may.settings, 'integrations', 'Integrations', Plug, 'GitHub, Bitbucket and other services TeamUp works with.'),
        ...org(may.feeds, 'feeds', 'Feeds', Radio, 'Events from your tools, posted into channels.'),
        ...org(may.apiKeys, 'api-keys', 'API keys for everyone', KeyRound, 'Who may make API keys, and every key in use.'),
      ],
    },
    {
      label: '',
      items: [
        ...org(may.settings, 'health', 'Health check', HeartPulse, 'What needs attention this week, emailed to administrators.'),
        ...org(may.settings, 'system', 'System health', Activity, 'How the server is doing.'),
      ],
    },
  ];
  return groups.filter((g) => g.items.length > 0);
}

/** The section a page and its ?tab= stand for, if the person may open it. */
export function findSection(groups: SettingsGroup[], page: SettingsPageId, tab: string | null): SettingsSection | undefined {
  if (!tab) return undefined;
  return groups.flatMap((g) => g.items).find((s) => s.page === page && s.tab === tab);
}
