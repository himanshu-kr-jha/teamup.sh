/**
 * What changed in TeamUp, newest first, in words for the people who use it.
 *
 * Add an entry at the top with each update worth telling people about. Its id is
 * the day it went out (a second one the same day adds a suffix, 2026-11-12-b),
 * and a new id is what makes What's new open by itself, once, for everybody.
 */

export type Area = 'meetings' | 'chat' | 'tasks' | 'calendar' | 'code' | 'drive' | 'mail' | 'app';

export interface Change {
  area: Area;
  title: string;
  body: string;
  /** Where to try it, if there is one place. */
  link?: string;
  /** Shown only to people who may do it, such as members.manage for adding members. */
  permission?: string;
  /** Only for a server that runs TeamUp Mail; every change in the mail area is too, without saying so. */
  needs?: 'mail';
  /** What a server without TeamUp Mail says instead, for a change that only mentions Mail in passing. */
  bodyWithoutMail?: string;
}

export interface Release {
  id: string;
  /** The day it went out, as YYYY-MM-DD. */
  date: string;
  title: string;
  changes: Change[];
  /** The heading on a server without TeamUp Mail, when the release is named after it. */
  titleWithoutMail?: string;
}

export const RELEASES: Release[] = [
  {
    id: '2027-01-03-newlook',
    date: '2027-01-03',
    title: 'A new look, and Stand-ups',
    changes: [
      {
        area: 'app',
        title: 'Every screen, redrawn',
        body: 'TeamUp has a new look: a calmer green, a new typeface, and the same buttons, lists and dialogs on every screen, in light and in dark. Nothing you use went away. Hover colours now show only where there is a pointer, so a tap on a phone leaves no row lit.',
      },
      {
        area: 'app',
        title: 'Some places moved',
        body: 'Calls, Calendar and Meeting notes are together under Meetings, Projects are in Tasks, and Leave, Settings and Organization are in your account menu at the bottom of the sidebar, where you also set your availability and theme. New is at the top of the sidebar, with search under it. A short note in the sidebar says where things went until you press Got it.',
      },
      {
        area: 'app',
        title: 'Activity, one page for what needs you',
        body: 'The bell is now a page of its own, Activity, at the top of the sidebar, with All, Mentions, Approvals and Feeds. It is the only place with a red number; other places show a dot when something is unread. A leave request in it opens the request, and on a phone you swipe an item left to mark it done.',
        link: '/activity',
      },
      {
        area: 'app',
        title: 'Ctrl+K and C, from anywhere',
        body: 'Press Ctrl+K (Cmd+K on a Mac) to go to the search box in the sidebar, and press it again for the box that finds people, channels, tasks and pages. Press C anywhere to open New, for a message, a channel, a task or a meeting.',
      },
      {
        area: 'app',
        title: 'Focus view',
        body: 'Focus view hides the sidebar, and in Chat the list of conversations too, so the conversation you are in is all that is left, as a column in the middle. Turn it on from your account menu or with Ctrl+. (Cmd+. on a Mac). Buttons in the header bring each part back, with its unread count.',
      },
      {
        area: 'app',
        title: 'On a phone',
        body: 'Five tabs run along the bottom, and More holds Drive, Projects, Leave, Organization, What\'s new and Settings. A conversation takes the whole screen and its message actions open in a sheet from the bottom. Swipe a task to mark it done, or hold it for its menu. In a call you get five buttons and six people a page, with a swipe to see the next six.',
      },
      {
        area: 'meetings',
        title: 'Meetings in one place',
        body: 'Calendar, Stand-ups, Past calls and Notes are tabs of Meetings, and old links still lead there. The calendar has a small month to move around in, a line for now across the week and Join on the meeting that is on, and Now shows beside Meetings in the sidebar while one is. A call has one control bar, a People panel with who is waiting, and Change layout for tiled or spotlight.',
        link: '/meetings',
      },
      {
        area: 'tasks',
        title: 'Change several tasks at once',
        body: 'Select several tasks in the list and change their status, assignee, labels or project, mark them blocked, or delete them, from the bar at the bottom. Filters that are on now sit beside Filter, so you can see what the board is showing.',
        link: '/tasks',
      },
      {
        area: 'drive',
        title: 'Drive as a grid',
        body: 'Drive can show your files as a grid as well as a list, and keeps your choice. Right-click a file for its menu, press Space to preview it, and open its details to see the owner, the size and who has access.',
        link: '/drive',
      },
      {
        area: 'meetings',
        title: 'Stand-ups have their own tab',
        body: 'Stand-ups now sit in their own tab under Meetings, after Calendar. Each one has Join and Attendance, and admins and team managers make, edit and archive them there. Links to a stand-up or its attendance that you saved still work.',
        link: '/meetings/standups',
      },
      {
        area: 'meetings',
        title: 'Take attendance, or not',
        body: 'A stand-up can now run without attendance: switch off Take attendance when you make or edit it. Nobody is then marked present or absent, and the join window and the camera rule do not apply. Days already taken are kept, and switching it back on counts again from that day.',
        link: '/meetings/standups',
      },
    ],
  },
  {
    id: '2027-01-01-mail',
    date: '2027-01-01',
    title: 'TeamUp Mail',
    titleWithoutMail: 'Meeting guests',
    changes: [
      {
        area: 'mail',
        title: 'Mail',
        body: 'If you have a mailbox, Mail is in the menu after Chat, and on a phone it takes the place of Settings along the bottom, which moves into your user menu. Folders are on the left, your conversations in the middle and the one you opened on the right; on a phone each is a screen of its own. Opening a conversation reads it everywhere, including in your mail app.',
        link: '/mail',
      },
      {
        area: 'mail',
        title: 'Archive, trash and spam, with Undo',
        body: 'Archive, move to trash or report spam from a conversation, or swipe a row to the left on a phone to archive it. Undo stays for ten seconds. On a laptop, J and K move through the list, Enter opens, E archives, # moves to trash, Shift+I and Shift+U mark read and unread, and / searches. Press ? for all of them.',
      },
      {
        area: 'mail',
        title: 'Pictures stay hidden until you say so',
        body: 'Pictures that live on other websites are not loaded until you press Show pictures, because loading one tells the sender you opened the mail. Always show pictures from this sender remembers a sender you trust. Settings, Notifications now says which new mail you want to hear about: all of it, only mail from inside the organization, or none.',
        link: '/settings',
      },
      {
        area: 'mail',
        title: 'Write, reply and forward',
        body: 'Press Compose in Mail, or C on a laptop, to write a message. On a laptop it opens as a panel at the bottom right, and you can keep several open while you read other mail; on a phone it takes the whole screen with Send at the top right. Reply, Reply all and Forward are under every conversation, with the message quoted below your answer. People in your organization show by name; any other address stays as you typed it.',
        link: '/mail',
      },
      {
        area: 'mail',
        title: 'Drafts keep themselves',
        body: 'What you write is saved every few seconds and when you leave, and Saved shows beside Send. Closing a message keeps it in Drafts, and opening it from Drafts carries on where you stopped. Discard asks first and deletes it.',
      },
      {
        area: 'mail',
        title: 'Attachments, Drive files and your signature',
        body: 'Attach files from your computer or from Drive. A message can carry 25 MB of attachments in all; a larger file is offered as a link to Drive instead, which people inside your organization can open, but people outside cannot, and the message says so. Your signature is in Settings, Mail, and goes below your new text and above the quote.',
        link: '/settings',
      },
      {
        area: 'mail',
        title: 'Shared inboxes',
        body: 'An address like orders@ can now be read by a group. People and teams who were given it see it under Shared in Mail, with its own unread count, and each conversation says who replied or who marked it handled. With the right to reply, pick the shared address in From when you write. Nobody is told about new mail there until they switch on Notify me about new mail here.',
        link: '/mail',
      },
      {
        area: 'mail',
        title: 'Aliases and team addresses',
        body: 'Administrators can make an alias that delivers to several people, and a team address such as sales@ that reaches a whole team and keeps up as people join and leave. Both are under Organization, Mail, next to shared inboxes.',
        link: '/organization',
      },
      {
        area: 'mail',
        title: 'Make a task, share to chat, save to Drive',
        body: 'Under More on a message in Mail: Make a task opens the task form with the subject and the sender filled in, and the task keeps a link back to the mail for people who can open it. Share to chat posts a card with the sender, subject and the start of the text into any conversation, and never links into your mailbox. Save to Drive, on an attachment or for all of them, puts a copy in a folder you can edit.',
        link: '/mail',
      },
      {
        area: 'mail',
        title: 'Automatic reply',
        body: 'Under Settings, Mail, turn on Automatic reply for the days you are away. When your leave is approved, one is made for those days and says so; you can change the words or turn it off. People who write to you get one answer, and mailing lists get none.',
        link: '/settings',
      },
      {
        area: 'mail',
        title: 'Answer an invitation in your mail',
        body: "A message that carries a calendar invitation now shows it in place: the title, the time in your own time zone (and the organizer's when it differs), the place or link, and who sent it. Accept, Maybe or Decline sends your answer from your own address, and the event goes on your calendar. A moved invitation updates it and a cancelled one takes it off.",
        link: '/mail',
      },
      {
        area: 'calendar',
        needs: 'mail',
        title: 'Invited events wait for your answer',
        body: 'An event that came by mail shows as Invited, Accepted, Maybe or Declined, with the same three buttons. Until you accept it, it is drawn outlined and does not count as busy time.',
        link: '/calendar',
      },
      {
        area: 'meetings',
        needs: 'mail',
        title: 'See who answered your guests',
        body: "When your organization has mailboxes, guests from outside are invited from your own address, and their Accept or Decline shows in the meeting's guest list as Accepted, Declined, Maybe or No answer yet.",
      },
      {
        area: 'mail',
        title: 'Choose what happens to a leaver\'s mail',
        body: 'When you deactivate somebody who has a mailbox, the dialog asks what to do with their mail: forward new mail to their manager for 30 days with an automatic reply and then keep it read-only, keep receiving it read-only for somebody, or stop receiving. The person who gets it finds it in Mail as the leaver\'s name followed by (left), and what they read there is recorded. The address stays reserved.',
        link: '/mail',
      },
      {
        area: 'mail',
        title: 'Read a mailbox, on the record',
        body: 'People who have the Read somebody else\'s mail permission can open one person\'s mailbox read-only under Organization, Mail, with a reason of at least 10 characters and for 1 hour to 7 days. A red band says the reading is recorded, nothing is marked read, Spam is not shown and pictures from outside never load. Every opening and everything listed, read or downloaded is kept there for good, and the person is not told. The owner\'s mailbox cannot be opened this way.',
        link: '/organization?tab=mail',
      },
      {
        area: 'mail',
        title: 'Your work address is how you sign in',
        body: 'Once your organization turns on TeamUp Mail mailboxes, you sign in with your work address instead of your personal email; your password stays the same, and an email at your personal address tells you when it changes. Your personal email becomes your recovery email: password reset links still go there, so you can always get back in. You can change it under Settings, Profile, by a link sent to the new one.',
        link: '/settings',
      },
      {
        area: 'mail',
        title: 'New members get their work address at once',
        permission: 'members.manage',
        body: 'With mailboxes on, Add member asks for the person\'s personal email and proposes their work address from their name, which you can edit before saving. Their mailbox is made with their account, and their welcome goes to their personal email with the address to sign in with and a link to choose their password.',
        link: '/organization',
      },
      {
        area: 'mail',
        title: 'See who wrote, at a glance',
        body: "In Mail, a message from a colleague shows their TeamUp picture, in the list and in the conversation, and one from your organization itself (noreply@, a shared inbox, a team address) shows its logo. Everybody else is shown by their initials: TeamUp never fetches a picture from outside, so a colleague whose picture lives on another site shows initials until they upload one in Settings, and a message that only claims to be from a colleague keeps its initials and says it could not be confirmed.",
        link: '/mail',
      },
      {
        area: 'mail',
        title: 'Your logo in the inboxes your mail reaches',
        permission: 'mail.manage',
        body: 'Under Organization, Mail, Brand logo in inboxes (BIMI) takes a logo for each of your domains as an SVG Tiny PS file, serves it, and shows the TXT record to add, with a live check. Yahoo, AOL and Fastmail can show it with that alone; Gmail also needs a VMC or CMC certificate, and Apple Mail a VMC, which your organization buys. Inboxes keep their own copy, so a new logo can take up to two days to show.',
        link: '/organization?tab=mail',
      },
      {
        area: 'meetings',
        title: 'Guests see who else is invited',
        bodyWithoutMail: "A guest's invitation and calendar now list everybody taking part, with the answers already in. People from your organization are listed by name. Other guests are listed by email address. The guest page still names the people from your organization and only counts the guests.",
        body: "A guest's invitation and calendar now list everybody taking part, with the answers already in. People from your organization are listed by name, with their work address when they have a TeamUp Mail mailbox. Other guests are listed by email address. The guest page still names the people from your organization and only counts the guests.",
        link: '/calendar',
      },
      {
        area: 'meetings',
        title: 'Hide guest list',
        body: "Turn on Hide guest list under a meeting's Guests to keep guests from seeing each other. Each invitation then names only the organizer and that guest, and the guest page names nobody else. Guests already invited get a short update, so their calendars drop the others. Your organization still sees every guest.",
        link: '/calendar',
      },
      {
        area: 'mail',
        title: 'Bring your old mail into TeamUp Mail',
        body: 'In Settings, Mail, choose Bring my old mail to copy the mail you already have into TeamUp. It can come from another mail service over IMAP with an app password, or from a file you saved from your old account, a .mbox or a Google Takeout .zip. You see how many messages are coming and how far the copy is, a copy that stops can be resumed, and at the end you see anything that could not be copied and why. Your old password is kept encrypted only while the copy may still need it, and is deleted when you cancel or 30 days after it last ran.',
        link: '/settings',
      },
      {
        area: 'mail',
        title: 'Other folders',
        body: 'Folders that came in with your old mail, or that your mail app made, now sit under Other folders in the folder list in Mail, with their unread counts and the folders inside them. On a phone, tap Other folders to open the row.',
        link: '/mail',
      },
      {
        area: 'mail',
        title: 'Download my mail',
        body: 'In Settings, Mail, Download my mail puts all your mail, or only the folders you choose, into one .zip file you can keep or use to move to another service. You get a notification when it is ready, and the link works for 7 days. Spam is left out.',
        link: '/settings',
      },
      {
        area: 'mail',
        title: 'Bring in the mail of many people',
        body: 'Under Organization, Mail you can connect Google Workspace or Microsoft 365 and copy the mail of several people at once. You pick the people, see a count for each, and no subjects are shown to you.',
        link: '/organization?tab=mail',
        permission: 'mail.manage',
      },
      {
        area: 'mail',
        title: 'Export mailboxes',
        body: 'People who may read other people’s mail can export a mailbox with a reason, and the owner can export every mailbox. Each export is recorded permanently with who asked, whose mail and why, and the person is not told. The owner also gets a short checklist for leaving TeamUp Mail.',
        link: '/organization?tab=mail',
        permission: 'mail.access',
      },
    ],
  },
  {
    id: '2027-01-01-chat',
    date: '2027-01-01',
    title: 'Channel names like team-design, and a tidier list',
    changes: [
      {
        area: 'chat',
        title: 'One way to write a channel name',
        body: 'Channel names are now lowercase letters, numbers and hyphens, like team-design, proj-q4-launch or help-it, as in Slack. Type a name any way you like when you make or rename a channel: capitals become lowercase and spaces become hyphens as you type, and the line under the box says what it will be called.',
        link: '/chat',
      },
      {
        area: 'chat',
        title: 'Existing channels were renamed to match',
        body: 'A channel called "Team Design" is now #team-design. A channel whose name was already written this way kept it; if two renamed channels came out the same, the older one kept the name and the newer one got -2 at the end. A name with no letters a-z or digits, such as one only in Hindi or emoji, became #channel. Channel admins can rename a channel from its settings, with the pencil beside its name.',
        link: '/chat',
      },
      {
        area: 'chat',
        title: 'Hide a conversation',
        body: 'Point at a conversation with somebody, or with a feed, and press ⋯ beside it, or right-click it, then Hide conversation. It leaves your list and nothing else changes: the messages stay, and the other person sees no difference. It comes back by itself the moment anything new is said in it, or when you open that person again from search or their profile, or call them. Changed your mind? Press Undo.',
        link: '/chat',
      },
    ],
  },
  {
    id: '2026-12-30-updates',
    date: '2026-12-30',
    title: 'Find what changed on your tasks',
    changes: [
      {
        area: 'tasks',
        title: 'Each card says what happened',
        body: 'A task with news you have not read says so on its card in a few words, such as "Pat commented", "2 new · Status: In Review" or "Olivia assigned you", with an amber edge, and it moves to the top of its column, even in Done or past Show more. Column headers say how many updated tasks they hold.',
        link: '/tasks',
      },
      {
        area: 'tasks',
        title: 'Updated, one press away',
        body: 'The "3 updated" button beside Filter shows only the tasks with news for you, from every view and project, until you press it again. The number on Tasks opens them straight away, and when the view you are in hides some, a line under the filters says how many, with Show them.',
        link: '/tasks?updated=1',
      },
      {
        area: 'tasks',
        title: 'New since you last looked',
        body: 'Opening a task with news draws a line above the comments and changes that came since you last opened it, as a conversation does above unread messages, and lights up for a moment the fields somebody changed, such as the status, the assignee or the due date.',
      },
    ],
  },
  {
    id: '2026-12-29-taskviews',
    date: '2026-12-29',
    title: 'A calmer task board',
    changes: [
      {
        area: 'tasks',
        title: 'Views across the top',
        body: 'The board opens on My tasks, or on My team grouped by person if you manage somebody. Overdue and Blocked show how many there are, and Everything is every task. Set the filters and the display you like and press Save view to keep it under your own name, on every device; a dot on a view says it has changes you have not saved.',
        link: '/tasks',
      },
      {
        area: 'tasks',
        title: 'One Filter button, with chips',
        body: 'Filter (or the F key) holds project, assignee, team, label, priority, due date and status. Each filter that is on shows as a chip you can remove, with Clear all beside them. Pick several projects at once, or No project for tasks in none; the board remembers them, and the address carries them, so you can send a filtered board to somebody. On the Projects page, View tasks opens the board on that project.',
        link: '/tasks',
      },
      {
        area: 'tasks',
        title: 'Slimmer cards, and Display',
        body: 'A card shows its key, title, who has it, when it is due (red when late), its priority and up to two labels. Display (Shift+V) groups the board by status, person, priority or project, sorts it, makes cards compact and chooses what they show. List is now one line per task. Empty columns fold to a thin strip, and when columns do not fit, arrows at the edge scroll to the rest.',
      },
      {
        area: 'tasks',
        title: 'Reports on their own page',
        body: 'Overview, By person, Scrum, History and Contribution are under Reports, one click from the board, and use the board\'s words: To Do, In Progress, Blocked and Done. They can be narrowed to projects too.',
        link: '/tasks/reports',
      },
      {
        area: 'tasks',
        title: 'Keys for the board',
        body: 'J and K, or the arrows, move between cards; Enter opens one and Space takes a quick look; M moves it to another column. Press ? for the full list. None of them fire while you are typing.',
      },
    ],
  },
  {
    id: '2026-12-29-taskpage',
    date: '2026-12-29',
    title: 'A calmer task page, and a quick look from the board',
    changes: [
      {
        area: 'tasks',
        title: 'The task page in two columns',
        body: 'A task now reads like a document: its title, description and conversation on the left, and its status, priority, assignee, due date, labels, project, followers and code in one compact panel on the right, each changed where it is shown. A blocked task says what it is waiting for in red at the very top. Comments and history are tabs with their counts, Comments first, and All shows both together.',
        link: '/tasks',
      },
      {
        area: 'tasks',
        title: 'What can wait is folded',
        body: 'An empty field is a small + Add link instead of an empty box. A long description shows its first lines with Show more, a run of changes by one person is one line in History that opens to each, and every fold says how much it holds. On a phone the panel shows status, assignee and due date, with All details for the rest.',
      },
      {
        area: 'tasks',
        title: 'Quick look, and keys for a task',
        body: 'Press Space on a card on the board, or choose Quick look in its menu, to open the task beside the board without leaving it; what you change there changes on the board at once, and Esc closes it. On a task or in a quick look, S changes the status, P the priority, A the assignee, D the due date, L adds a label, C writes a comment and E edits the description. Press ? for the list.',
        link: '/tasks',
      },
    ],
  },
  {
    id: '2026-12-29-callself',
    date: '2026-12-29',
    title: 'Calls always reach somebody',
    changes: [
      {
        area: 'meetings',
        title: 'No call with only you in it',
        body: 'A channel with nobody else in it, and a direct message with somebody who has left, no longer show a Call button, as your own chat never did. Start a call waits until you have chosen somebody. If a call still cannot reach anybody, you are told why instead of sitting in an empty call.',
        link: '/calls',
      },
    ],
  },
  {
    id: '2026-12-28-search',
    date: '2026-12-28',
    title: 'Search finds people, a chat with yourself, and formatted tasks',
    changes: [
      {
        area: 'app',
        title: 'The search at the top finds people and groups',
        body: 'Type a name in the search box at the top and it lists people, groups, messages, files and tasks, each in its own section. People and groups show from the first letter. Pick a person to open your chat with them, use the arrow keys and Enter to choose, or See all messages for the full search.',
      },
      {
        area: 'chat',
        title: 'Message yourself',
        body: 'Your own chat, with your name and (You), is pinned at the top of your conversations. Keep notes, links and files there; search for your name or "you" to find it. Files you send yourself are also in your Drive, in Sent to myself, and count once against your storage. Delete it in the chat, or forever in Drive, and it goes from both.',
        link: '/chat',
      },
      {
        area: 'tasks',
        title: 'Formatted task descriptions and comments',
        body: 'Write **bold**, *italic*, `code`, # headings, - bullets, 1. numbered lists, - [ ] task boxes, > quotes, links and tables in a task description or comment, and it shows formatted instead of with the marks. So do blocked-on notes, meeting minutes, calendar event details, stand-up notes, project descriptions, and leave and attendance notes. While you write, a preview shows how it will look. Previews, search results and notifications show the words without the marks.',
        link: '/tasks',
      },
      {
        area: 'app',
        title: 'Faster for big teams',
        body: 'Your conversations, the search at the top and the task list now answer faster, most of all in organizations with many channels and people.',
      },
    ],
  },
  {
    id: '2026-12-26-apikeys',
    date: '2026-12-26',
    title: 'API keys and AI agents on your tasks',
    changes: [
      {
        area: 'tasks',
        title: 'Your own API keys',
        body: 'Settings, API keys makes a key for a script or an AI agent to work with TeamUp tasks and projects as you. Name it, choose read-only or read-write, and when it expires: in 30, 90 or 365 days, or never. The key is shown once, with a Copy button and setup ready to paste for Claude Code, Cursor, other AI tools and curl. You are warned a week before a key expires, and you can revoke one at any time; it stops working at once.',
        link: '/settings?tab=api-keys',
      },
      {
        area: 'tasks',
        title: 'Let an AI agent use TeamUp tasks',
        body: 'AI agents such as Claude Code and Cursor connect to TeamUp with your key and can then list your tasks, search them, read a task with its comments and linked code, make tasks, change their status, assignee, priority, dates and labels, comment, and start a branch for a task. Ask in plain words, such as "What TeamUp tasks are assigned to me?" or "Create a task in PHO: Login fails on Safari, assign it to me".',
      },
      {
        area: 'tasks',
        title: 'Never more than you can do',
        body: 'A key can do only what its owner can, only on tasks and projects, and never delete a task. Everything changed with a key shows "via API key" and its name on the task, and is in the audit log. Administrators see and revoke everybody\'s keys in Organization, API keys, and can turn keys off for everybody or stop keys that never expire.',
      },
    ],
  },
  {
    id: '2026-12-25-feeds',
    date: '2026-12-25',
    title: 'Feeds: builds, deploys and pull requests in TeamUp',
    changes: [
      {
        area: 'code',
        title: 'Events from your tools, as cards',
        body: 'Builds, images, deploys, rollbacks, pull requests and pushes from Tekton, Harbor, GitLab, GitHub, Bitbucket, servers and any script now post into TeamUp as cards, to a channel, a person or a whole team. A feed gives you one web address to paste into the tool. Each change gets one thread, whose card shows its latest status, so a channel does not fill up with updates.',
      },
      {
        area: 'code',
        title: 'Only what matters rings',
        body: 'Failures and rollbacks notify phones; everything else just posts its card. A Harbor scan that finds serious problems shows as an amber warning. Each feed can be limited to the projects, branches and kinds of event you care about, or to failures only.',
      },
      {
        area: 'chat',
        title: 'Where to make one',
        body: 'Channel administrators make feeds for their channel in the channel\'s settings, under Feeds. Administrators make them for any channel, person or team in Organization, Feeds. Anybody can have up to ten feeds of their own in Settings, Profile, My feeds, such as a GitHub feed of the repositories they work on. A feed can post to several places, each with its own filters, and you can add or remove places later.',
        link: '/settings',
      },
      {
        area: 'app',
        title: 'Smaller fixes',
        body: 'Opening a conversation no longer takes the cursor back into the message box after you have started typing or clicked elsewhere. Disconnecting Google Calendar while it was syncing no longer leaves your Google meetings showing to others as busy time. Calls stay working in upcoming versions of Chrome.',
      },
    ],
  },
  {
    id: '2026-12-19-viewer',
    date: '2026-12-19',
    title: 'Step through pictures, and safer files',
    changes: [
      {
        area: 'chat',
        title: 'Step through pictures',
        body: 'An opened picture now shows where it is among the others, such as 3 of 12. Go to the next or previous one with the arrows, the arrow keys, or a swipe on a phone, through every picture in the chat, thread, task comments, meeting chat or Drive folder you opened it from. Who sent it and when are shown under its name.',
      },
      {
        area: 'app',
        title: 'Files are what they say they are',
        body: 'A file named as a picture, video, sound or PDF that is really something else is refused when it is sent or added to Drive, and the sender is told why. It is removed at once, so nobody can open it.',
      },
      {
        area: 'app',
        title: 'Programs ask before they download',
        body: 'Downloading a program, a script or a document with macros, such as setup.exe or Budget.xlsm, first says what it is and who sent it, and downloads only once you choose Download anyway. Such files can still be shared, since a team may need them.',
      },
    ],
  },
  {
    id: '2026-12-19-teams',
    date: '2026-12-19',
    title: 'Drive: team folders, conversations and leavers',
    changes: [
      {
        area: 'drive',
        title: 'A folder for every team',
        body: 'Every team you are on, or run, has its own folder under Team folders in Drive. Everybody on the team can upload, make folders, rename, move and share there, and a file still counts towards the storage of whoever uploaded it. Members of a team\'s sub-teams do not see its folder, and renaming a team renames its folder. Administrators see how much each team folder holds in Organization, Storage, but not what is in it.',
        link: '/drive',
      },
      {
        area: 'drive',
        title: 'The organization folder',
        body: 'Organization in Drive holds what your organization shares with everybody: every member can open and download what is there, and those who manage storage can add to it and let people or teams edit parts of it, such as a Policies folder kept by HR.',
      },
      {
        area: 'drive',
        title: 'A deleted team\'s files are kept',
        body: 'Deleting a team on the Teams screen asks who should have its folder, the team\'s manager by default, and says how many files it holds. The folder moves into that person\'s My files as "Sales (team folder)", with every file still its owner\'s, and they are told with a notification. An empty team folder is simply removed.',
      },
      {
        area: 'drive',
        title: 'Nothing is lost when somebody leaves',
        body: 'Deactivating a member on Organization, Members now asks who should have their Drive files, their manager by default, and says how many files there are and how much they hold. Their My files moves into that person\'s My files as a folder named after them, trash included, and files they kept in team or shared folders stay where they are and become that person\'s. Links and sharing keep working, and the receiver is told with a notification. If the receiver would then be over their storage, the dialog says so first.',
      },
      {
        area: 'drive',
        title: 'Shared in conversations',
        body: 'Drive has a Shared in conversations section listing the files you sent in chats, task comments and meetings, which count towards your storage. Sort them by size to see what is filling it. From each file\'s menu you can preview or download it, even after leaving the conversation, go to where it was sent, save a copy to My files, or remove it from the conversation.',
        link: '/drive/conversations',
      },
      {
        area: 'drive',
        title: 'Save to Drive',
        body: 'Choose Save to Drive from the menu of a file in a chat, on a task comment or in a meeting\'s chat, then pick a folder. The copy in Drive is yours, counts towards your storage, and stays when the conversation\'s file is gone.',
      },
      {
        area: 'drive',
        title: 'Send a Drive file into a chat or onto a task',
        body: 'The paperclip in a chat and Attach on a task comment now offer From Drive, and a file\'s menu in Drive has Send to... for conversations and tasks. A copy goes, so everybody there can open it whoever the file is shared with in Drive, and it counts towards your storage, as the picker says before you send.',
        link: '/drive',
      },
    ],
  },
  {
    id: '2026-12-19-drive',
    date: '2026-12-19',
    title: 'Drive: share, find, and whole folders in and out',
    changes: [
      {
        area: 'drive',
        title: 'Share with people and teams',
        body: 'Choose Share from a file\'s or folder\'s menu and add people or teams, each as a Viewer, who can open and download, or an Editor, who can also upload, rename, move and share. Whatever is in a shared folder is shared too, including what is added later. A team keeps up with its members: somebody added to the team has access at once, and somebody who leaves it loses it. People you add are told with a notification; a team is not, so a large team is not flooded.',
      },
      {
        area: 'drive',
        title: 'Shared with me',
        body: 'Drive has a Shared with me section listing what others shared with you or with your teams, newest first, with who shared it and whether you may view or edit it. A file you upload into somebody else\'s folder is yours and counts towards your storage.',
        link: '/drive/shared',
      },
      {
        area: 'drive',
        title: 'A link for the whole organization',
        body: 'Turn on "Anyone in your organization with the link can view" and copy the link: anybody in the organization who has it can open the file or folder, but not change it. Nobody outside the organization can, and a link to something you may not open says only that it does not exist or is not yours to see.',
      },
      {
        area: 'drive',
        title: 'Search Drive',
        body: 'Type in the search box at the top of Drive and the files and folders whose names hold your words appear as you type, best match first, each with the folders it is in. On a phone, press the search button beside My files and Trash.',
        link: '/drive',
      },
      {
        area: 'drive',
        title: 'Sort the way you like',
        body: 'Sort by name, by when something last changed, or by size, either way round, with folders always on top. Numbers in names go in order, so 2 comes before 10, and your choice is remembered for every folder in this browser.',
      },
      {
        area: 'drive',
        title: 'Upload a whole folder',
        body: 'On a laptop, press Upload folder, or drag a folder from your computer onto the list or onto a folder, and everything in it goes up with its folders as they were.',
      },
      {
        area: 'drive',
        title: 'Drag to move, and download folders as a zip',
        body: 'Drag files or folders onto a folder, or onto a folder in the path at the top, to move them there; with several selected, dragging one moves them all. Download on a folder, or on several things selected at once, saves them as one zip file.',
      },
    ],
  },
  {
    id: '2026-12-18-drive',
    date: '2026-12-18',
    title: 'Drive: your own files',
    changes: [
      {
        area: 'drive',
        title: 'My files',
        body: 'Drive is in the menu, after Tasks, and on a phone along the bottom. Upload as many files as you like at once, or drag them onto the list or onto a folder, and keep them in folders of your own. Pictures, PDFs, videos and audio open where they are; anything else downloads. Rename, move and download from each file\'s menu, or press F2 to rename and Delete to move to the trash.',
        link: '/drive',
      },
      {
        area: 'drive',
        title: 'A trash that keeps things for 30 days',
        body: 'Moving something to the trash can be undone at once, and from the trash it can be restored to where it was for 30 days, after which it is deleted forever. Files in the trash still count towards your storage until they are deleted, so emptying the trash frees space.',
      },
    ],
  },
  {
    id: '2026-12-17-storage',
    date: '2026-12-17',
    title: 'Storage, and taking back a file you sent',
    changes: [
      {
        area: 'app',
        title: 'See how much you store',
        body: 'Settings has a Storage tab with how much you use of your space, and what it is: files you sent in chat, on task comments and in meetings. Everybody has 5 GB unless an administrator gives them more. Near the limit a banner says so, and once it is reached new files are refused with the reason and a link to your storage. Nothing is ever deleted because of it.',
        link: '/settings?tab=storage',
      },
      {
        area: 'chat',
        title: 'Remove a file you sent',
        body: 'Open the menu beside a file you sent, in a conversation, on a task comment or in a meeting\'s chat, and choose Remove file. The message stays and says "File removed by the sender", nobody can open the file any more, and the space it took is yours again at once. A copy somebody forwarded is theirs and stays.',
      },
      {
        area: 'app',
        title: 'Storage for administrators',
        body: 'Organization has a Storage tab, for whoever may manage storage: the whole organization\'s use with an optional limit, the default for each person, everybody\'s use and quota, each team\'s, and who changed which quota when.',
      },
    ],
  },
  {
    id: '2026-12-17-guests',
    date: '2026-12-17',
    title: 'Guests stay in a meeting through a refresh',
    changes: [
      {
        area: 'meetings',
        title: 'A guest who refreshes the page is back in at once',
        body: 'A guest who joined by link and reloads the page, by accident or to get past a stuck screen, goes straight back into the meeting with the same name, microphone, camera and background, and everybody else sees them drop for a moment rather than a second guest arriving. A guest who left, or whom the organizer removed, is not let back in by a reload, and a meeting that ended meanwhile says so.',
      },
      {
        area: 'meetings',
        title: 'Back asks a guest before leaving',
        body: 'On a phone, the Back gesture during a meeting asks a guest whether to leave instead of dropping them out, and closing the tab asks first too.',
      },
    ],
  },
  {
    id: '2026-12-17-drop',
    date: '2026-12-17',
    title: 'Drag and drop files',
    changes: [
      {
        area: 'chat',
        title: 'Drop files anywhere on a conversation',
        body: 'Drag files from a folder onto a channel or a direct message, over the messages or the message box, and let go. The conversation shows where they are going while you drag, and they wait above the message box, as the paperclip would leave them, until you press Send.',
      },
      {
        area: 'tasks',
        title: 'Drop files on a task\'s comments',
        body: 'Drop files on the Comments of a task and they are attached to your comment, ready to post. The comment box opens by itself if it was closed.',
      },
      {
        area: 'app',
        title: 'Drop a picture wherever you can choose one',
        body: 'Your profile picture, and for administrators the organization\'s logo, call backgrounds and background pictures, and the CSV file for importing members, all take a file dropped on them too. A file of the wrong kind or too large is named with the reason, and where only one file goes, the first one you drop is used. A file let go anywhere else is ignored, rather than the browser leaving TeamUp to open it.',
      },
    ],
  },
  {
    id: '2026-12-16-mfiles',
    date: '2026-12-16',
    title: 'Pictures and files in a meeting',
    changes: [
      {
        area: 'meetings',
        title: 'Share pictures and files in a call',
        body: 'In a call, open the chat and press the paperclip, paste a screenshot, or drop files on the chat. Everybody in the call sees a picture in place and opens it larger, opens a PDF to read it, and downloads anything else. Guests can share and open files too, while the call is on. A file can be up to 16 MB.',
      },
      {
        area: 'meetings',
        title: 'Files stay with the call',
        body: 'After the call, the people who were invited to it or joined it still open its files from the call log, beside the chat. Nobody else can, and guests cannot once the call has ended.',
        link: '/calls',
      },
    ],
  },
  {
    id: '2026-12-13-search',
    date: '2026-12-13',
    title: 'Search that opens the message',
    changes: [
      {
        area: 'chat',
        title: 'A search result opens the message itself',
        body: 'Pick a message in the search box and the conversation opens at that message, scrolled to the middle and lit for a moment, however long ago it was written. A reply opens its thread beside the conversation at that reply. Scroll down to read on, or press Jump to the newest to go back; messages that arrive meanwhile wait behind that button and are counted on it.',
      },
      {
        area: 'chat',
        title: 'A search page with filters',
        body: 'The last row of the search box, See all results, opens a page with every match. Narrow it by channel, person and day, show more results 25 at a time, and keep the filters in the address so Back and a reload find them again. On a phone the filters fold behind a Filters button.',
        link: '/search',
      },
      {
        area: 'chat',
        title: 'Channel names are one of a kind',
        body: 'A new channel cannot take the name of another one in your organization, whatever the case and whether or not you can see it, and a name is at most 80 characters. The form says what is wrong right under the Name field.',
      },
      {
        area: 'meetings',
        title: 'The calls list by channel, and fresh when a call ends',
        body: 'Filter the calls list by channel, see who started each call, and watch a call turn to ended without reloading. A guest who joined by link sees the call renamed at once.',
        link: '/calls',
      },
      {
        area: 'tasks',
        title: 'Who is around, on a task',
        body: 'The person a task is assigned to wears a status dot on the board and on the task page, which also says it in words, such as Away or On leave until 18 Dec.',
        link: '/tasks',
      },
      {
        area: 'app',
        title: 'Rename the organization and a team',
        body: 'Organization, then Appearance, has the organization name, with its subdomain shown beside it. Each team has a Rename button, for administrators and for whoever runs the team.',
        link: '/organization',
      },
    ],
  },
  {
    id: '2026-12-13-recording',
    date: '2026-12-13',
    title: 'Record a call',
    changes: [
      {
        area: 'meetings',
        title: 'Start recording, and everybody is told',
        body: 'Owners, admins and managers can press Start recording among the call buttons. Everybody in the call, guests included, sees "This call is now being recorded" with who started it, and can press OK or Leave call, and a red notice stays at the top of the call until it stops. Somebody who joins later is told as they join, and the meeting chat notes each start and stop. Recording is off until an administrator turns it on in Organization settings, Calls, and the server has to have its recorder running; until then the button says why it cannot be used.',
        link: '/organization?tab=calls',
      },
      {
        area: 'meetings',
        title: 'Watch it afterwards',
        body: 'A recording is in the call log, with its length and size, to play or download, and the calls list marks a recorded call. Whoever started it is told in the bell when it is ready. It is kept for 90 days unless your administrator chooses otherwise, and whoever started it can delete it sooner.',
        link: '/calls',
      },
    ],
  },
  {
    id: '2026-12-13-mine',
    date: '2026-12-13',
    title: 'Your own tasks come first',
    changes: [
      {
        area: 'tasks',
        title: 'Tasks opens on the board, with your work on top',
        body: 'The Tasks page now opens on the board, on All tasks. In every column the tasks assigned to you come first, then the ones you follow, then a line saying "Everyone else" and the rest. Yours have a coloured stripe and a tint, and say why they are yours, "Assigned to you" or "Following". Pick My tasks and TeamUp remembers it next time. Overview is still a tab away.',
        link: '/tasks',
      },
    ],
  },
  {
    id: '2026-12-13-import',
    date: '2026-12-13',
    title: 'Importing people, made safe to repeat',
    changes: [
      {
        area: 'app',
        title: 'If an import is cut short, import the same file again',
        body: 'When you add people from a spreadsheet and the import runs out of time, the rows it did not reach are marked "not attempted", and importing the same file again adds them. If the answer never reached you, importing the same file again gives everybody who has not signed in yet a new temporary password, marked "reissued", and people who have already signed in are left alone.',
      },
    ],
  },
  {
    id: '2026-12-04-popout',
    date: '2026-12-04',
    title: 'A call that floats over everything',
    changes: [
      {
        area: 'meetings',
        title: 'The call stays on top while you present',
        body: 'In Chrome and Edge on a computer, leaving the TeamUp tab during a call pops the call out into a small window of its own that stays on top of your other tabs and apps, so when you share a tab or switch to a document you still see everybody. It has your microphone, camera and share buttons, and Leave. Come back to the tab and the call is back in it. Pop out, at the top of a call, does the same any time.',
      },
      {
        area: 'meetings',
        title: 'See who is in a call before you answer',
        body: 'When somebody rings you into a call that people are already in, the ring shows their faces and says who they are, such as "Olivia and Pat are in the call", and adds whoever comes in while it rings.',
      },
    ],
  },
  {
    id: '2026-12-02-smartnames',
    date: '2026-12-02',
    title: 'Calls named after who is in them',
    changes: [
      {
        area: 'meetings',
        title: 'Every call has a proper name',
        body: 'A call nobody named is called after the people in it, as you see it: when Olivia calls Bob, Bob sees "Call with Olivia" and Olivia sees "Call with Bob". A bigger call is "Call with Alice, Pat and 2 others", and a call from a channel is "#design call". You see the same name in the call window, the ring, the calls list, your calendar, the call log and the meeting notes, and in the browser tab while you are in it. A meeting you named keeps its name.',
        link: '/calls',
      },
      {
        area: 'meetings',
        title: 'Rename a call while it is on',
        body: 'Whoever started a call, or somebody who runs meetings, can click its name at the top of the call, or choose Rename the call under More, and give it a new one. Everybody in the call sees the new name at once, and the calls list and the call log keep it.',
      },
    ],
  },
  {
    id: '2026-12-02-recurring',
    date: '2026-12-02',
    title: 'Meetings that repeat',
    changes: [
      {
        area: 'calendar',
        title: 'Make any meeting repeat',
        body: 'When you schedule a meeting, Repeats offers every day, every weekday, weekly or every two weeks on the days you pick, or monthly on the same date or the same weekday, such as the second Tuesday. It can go on, stop on a date or stop after a number of meetings. Each one is on everybody\'s calendar, reminds them and is joined like any meeting, with its own log and notes, and it stays at the same time when the clocks change.',
        link: '/calendar',
      },
      {
        area: 'calendar',
        title: 'This meeting, this and following, or all',
        body: 'Editing or cancelling one meeting of a series asks which: this one alone, this one and the ones after it, or all of them. Moving or cancelling one leaves the others where they are.',
      },
      {
        area: 'meetings',
        title: 'Guests get the whole series at once',
        body: 'A guest invited to a recurring meeting gets one invitation that adds every meeting to their calendar, and one link that always opens the meeting that is on or next. A meeting moved or cancelled on its own changes only that one in their calendar.',
      },
    ],
  },
  {
    id: '2026-12-01',
    date: '2026-12-01',
    title: 'A proper invitation and waiting room for guests',
    changes: [
      {
        area: 'meetings',
        title: 'Guests get a real invitation',
        body: 'People you invite to a meeting from outside now get an email with your organization\'s logo and name, the meeting, its time in their time zone, who is invited, and a Join meeting button. It comes as a calendar invitation too, so Gmail, Outlook and Apple Mail offer to answer it and add it to their calendar. A new time or a new name updates the event they have, and cancelling takes it off their calendar.',
        link: '/calendar',
      },
      {
        area: 'meetings',
        title: 'A waiting room for guests',
        body: 'A guest who opens the link early sees the meeting, its time in their own time zone, how long until it starts or how late it is running, who organizes it and who is invited, and that the note-taker is on if it is. They can check their camera and microphone meanwhile, and they go in by themselves as soon as somebody starts the meeting. A cancelled or finished meeting says so.',
      },
    ],
  },
  {
    id: '2026-11-29-e',
    date: '2026-11-29',
    title: 'Joining dates, and old leave given a type',
    changes: [
      {
        area: 'app',
        title: 'Leave is earned from the month you joined',
        body: 'Whoever manages members or approves leave can set somebody\'s joining date, under Organization, Members, Edit, or on their allowance under Leave & holidays. Leave is earned from that month; without one, from when the account was made. A new leave type now earns the whole of the year it is made, and nothing for the years before. You see your joining date with your balance.',
        link: '/leave',
      },
      {
        area: 'app',
        title: 'Give leave from before leave types a type',
        body: 'Changing leave recorded before there were leave types now offers the types, so it can count against an allowance from then on, with the days and what is left shown as you choose. No type keeps it uncounted. A change you make to your own approved leave asks for it again, as before.',
        link: '/leave',
      },
    ],
  },
  {
    id: '2026-11-29-d',
    date: '2026-11-29',
    title: 'Leave is approved, and counted',
    changes: [
      {
        area: 'app',
        title: 'Ask for leave, and your manager approves it',
        body: 'Leave you ask for under Leave, or by choosing On leave as your status, now goes to your manager to approve, or to HR if you have no manager. Until then it shows as Leave asked on the calendar and in attendance. You are told when it is approved or turned down, with any note. You can withdraw a request, and cancel approved leave until it starts.',
        link: '/leave',
      },
      {
        area: 'app',
        title: 'Leave types and what you have left',
        body: 'An administrator can set types of leave, such as Casual 12 days a year, with how many unused days carry over. Days are earned a twelfth each month. Leave shows your balance, and asking says how many working days it is and what will be left. Asking for more than you have still works, marked as over for whoever decides.',
        link: '/leave',
      },
      {
        area: 'app',
        title: 'Leave requests for approvers',
        body: 'Managers, and anybody given Approve leave, find Leave requests in the profile menu, with a count of what is waiting. Each shows the days, the balance after, and whether it goes over. Under Organization, Leave & holidays also keeps the working days, each person\'s allowance with changes such as an opening balance, and everybody\'s balances to download.',
        link: '/leave/requests',
      },
    ],
  },
  {
    id: '2026-11-29-c',
    date: '2026-11-29',
    title: 'Messages can be changed for 3 minutes',
    changes: [
      {
        area: 'chat',
        title: 'Edit or delete within 3 minutes',
        body: 'A message can be edited or deleted for 3 minutes after it is sent. After that it stays as it is, for everybody, channel administrators included, so a conversation people have read does not change underneath them.',
        link: '/chat',
      },
    ],
  },
  {
    id: '2026-11-29',
    date: '2026-11-29',
    title: 'Newest conversations on top',
    changes: [
      {
        area: 'chat',
        title: 'Newest conversations on top',
        body: 'Channels and direct messages each keep the one with the latest message at the top, and it moves there the moment somebody writes. Conversations nobody writes in sink to the bottom. A reply in a thread does not move a conversation.',
        link: '/chat',
      },
    ],
  },
  {
    id: '2026-11-28-b',
    date: '2026-11-28',
    title: 'Forward several messages at once',
    changes: [
      {
        area: 'chat',
        title: 'Forward several messages at once',
        body: 'Choose Select messages from a message\'s menu, or hold a finger on a message on a phone, then tick the others you want and press Forward. They arrive in the order they were written, each marked Forwarded, with their files. Esc or the cross stops selecting.',
        link: '/chat',
      },
    ],
  },
  {
    // Went out on the 28th. The id stays as it was, so nobody is shown it twice.
    id: '2026-11-27',
    date: '2026-11-28',
    title: 'Large files send again',
    changes: [
      {
        area: 'chat',
        title: 'Large files send again',
        body: 'A zip, a video or any other file of more than 16 MB stopped with "Cannot read properties of null". Files that size go up in parts, so a dropped connection picks up where it left off, and they now send as smaller ones do.',
      },
    ],
  },
  {
    id: '2026-11-25',
    date: '2026-11-25',
    title: 'Words offered as you type',
    changes: [
      {
        area: 'chat',
        title: 'Words offered as you type',
        body: 'On a computer, up to three words are offered over the message box while you write. Press Tab for the marked one, Down for the next, or click one; Esc puts them away and Enter still sends. They learn from the messages you send, and what they learn never leaves your browser. Turn them off or clear them in Settings, under Appearance.',
        link: '/chat',
      },
    ],
  },
  {
    id: '2026-11-22-c',
    date: '2026-11-22',
    title: 'Your video stays sharp with a background on',
    changes: [
      {
        area: 'meetings',
        title: 'Your video stays sharp with a background on',
        body: 'On a computer without a graphics card, a blur or a background slowed your camera to a few pictures a second, and the others were then sent the smallest copy of your video. Your camera now keeps its pace with a background on, so the others see you as sharply as without one.',
        link: '/calls',
      },
    ],
  },
  {
    id: '2026-11-22-b',
    date: '2026-11-22',
    title: 'Screens fit phones better',
    changes: [
      {
        area: 'app',
        title: 'Dialogs fit a phone',
        body: 'Starting a call, scheduling a meeting, making a channel and its settings no longer run off the right edge of a phone when somebody has a long name, and the close button is easier to tap.',
      },
      {
        area: 'meetings',
        title: 'Your camera preview reads clearly',
        body: 'On the screen before a call, "Your camera is off" is no longer hidden behind the buttons on a phone.',
      },
      {
        area: 'chat',
        title: 'Room for a thread on a laptop',
        body: 'With a thread open, the list of conversations steps aside on a laptop so the conversation keeps its width. Close the thread to see the list again.',
      },
      {
        area: 'app',
        title: 'A page that is not there says so',
        body: 'A mistyped or old address shows "Page not found" with a way home, instead of a blank page, and the old /admin address opens Organization.',
      },
    ],
  },
  {
    id: '2026-11-22',
    date: '2026-11-22',
    title: 'Change or remove a task\'s due date',
    changes: [
      {
        area: 'tasks',
        title: 'Change or remove a task\'s due date',
        body: 'On a task\'s page, pick a new day under Due Date to move it, or press Remove to take the date off. The scrum table, the calendar and the overdue counts follow straight away, and the task\'s history says what changed.',
        link: '/tasks',
      },
    ],
  },
  {
    id: '2026-11-21-c',
    date: '2026-11-21',
    title: 'Your camera and microphone start sooner',
    changes: [
      {
        area: 'meetings',
        title: 'Your background is ready when you join',
        body: 'With a blur or a background chosen, it gets ready while you are on the screen before the call and stays ready for your next call, so your camera comes on without the wait.',
        link: '/calls',
      },
      {
        area: 'meetings',
        title: 'Your room stays hidden from the first moment',
        body: 'Your camera now goes out with your background from its very first picture. If the background is still getting ready, your tile says "Starting your background" and nothing is sent until it is.',
      },
      {
        area: 'meetings',
        title: 'Your microphone level shows at once',
        body: 'On the screen before a call, the level moves as soon as your microphone is on, and noise cancellation joins in a moment later.',
      },
    ],
  },
  {
    id: '2026-11-21-b',
    date: '2026-11-21',
    title: 'Calls that keep talking on a weak connection',
    changes: [
      {
        area: 'meetings',
        title: 'Voice first when your connection is weak',
        body: 'If your internet stays weak for a few seconds in a call, your camera pauses and other people’s videos stop coming to you, so the voices stay clear both ways. A note over the call says why, and you can turn video back on anyway. Once your connection has been good for a while, video comes back by itself, your camera too if it was on.',
        link: '/calls',
      },
      {
        area: 'meetings',
        title: 'Everybody sees why',
        body: 'When somebody’s camera pauses for a weak connection, their picture in the call says “Camera paused: weak connection” instead of just going dark, also in the small call window and for people who join later.',
      },
      {
        area: 'meetings',
        title: 'Audio only, when you choose',
        body: 'On mobile data? Choose Audio only from the call’s More menu: no video either way, to save data, and the others see that you are on audio only.',
      },
    ],
  },
  {
    id: '2026-11-21',
    date: '2026-11-21',
    title: 'Say what a blocked task is blocked on',
    changes: [
      {
        area: 'tasks',
        title: 'Blocked asks why',
        body: 'Marking a task Blocked, from the board, its menu or the task page, now asks what it is blocked on: a short note, and if you like the person and the task it is waiting for. The reason shows on the card and on the task, where you can change it, and it goes away by itself when the task moves on. The task\'s history keeps what it said.',
        link: '/tasks?tab=board',
      },
      {
        area: 'tasks',
        title: 'Blocked on, at the end of the scrum',
        body: 'In the Scrum tab, blocked tasks now sit in their own Blocked on column after Done, each with what it is waiting for, instead of among Task 1, 2, 3. A task keeps its place in your order and goes back there once it is unblocked. Saved scrums keep the reasons as they were.',
        link: '/tasks?tab=scrum',
      },
    ],
  },
  {
    id: '2026-11-20-b',
    date: '2026-11-20',
    title: 'Calls on your calendar show when you were really there',
    changes: [
      {
        area: 'calendar',
        title: 'Looking into a call again no longer fills your day',
        body: 'If you were in a stand-up in the morning and looked into its room again in the evening, your calendar showed one block from the morning to the evening. Now it shows a block for each time you were really there. A quick reload or a dropped connection that comes back within ten minutes still counts as one, and being in from your laptop and your phone at once is one block.',
        link: '/calendar',
      },
      {
        area: 'meetings',
        title: 'The call log lists each time somebody was in',
        body: 'Who was there in a call’s log now gives each time a person was in, such as 8:30 AM to 9:35 AM and 8:17 PM to 8:18 PM, instead of their first join to their last leave.',
      },
    ],
  },
  {
    id: '2026-11-20',
    date: '2026-11-20',
    title: 'The scrum is a table you arrange yourself',
    changes: [
      {
        area: 'tasks',
        title: 'One row per person, their tasks across',
        body: 'The Scrum tab now reads like a team sheet: each person, their lead, then their open tasks as Task 1, Task 2, Task 3 and on, each with its due date and status, and what they finished since the last scrum at the end. Blocked and late tasks are marked in red, tasks somebody was added to say so, and any task opens with a click. On a phone the names stay put with each person\'s lead under their name, and the tasks scroll sideways one wide column at a time.',
        link: '/tasks?tab=scrum',
      },
      {
        area: 'tasks',
        title: 'Put people and tasks in your own order',
        body: 'Drag the handle beside a name to move the person, or the handle on a task to make it Task 1. From the keyboard, press Space on a handle, move it with the arrow keys and press Space again. Your order is kept for you on every device, for each team you look at, and nobody else sees it. Anybody or anything new goes at the end. A completed scrum keeps the order and the leads you had, and History shows it as the same table.',
        link: '/tasks?tab=scrum',
      },
    ],
  },
  {
    id: '2026-11-19-h',
    date: '2026-11-19',
    title: 'Your organization’s own call backgrounds',
    changes: [
      {
        area: 'meetings',
        title: 'Backgrounds chosen by your organization',
        body: 'The pictures you can put behind your camera are now the ones your organization has added, and only those. The blurs and the company backgrounds with your name on are still there. If you had one of the old pictures or one of your own, your camera goes back to no background; pick one of your organization’s from the background menu.',
        link: '/calls',
      },
      {
        area: 'app',
        title: 'Administrators add the pictures',
        body: 'On Organization, Appearance, an administrator adds a set of background pictures at once, names them, puts them in order and removes any. Everybody can choose them in their next call.',
      },
      {
        area: 'meetings',
        title: 'No more endless mirror when you present',
        body: 'When you share your screen, you now see a card saying you are presenting, with a button to stop, instead of your own screen inside itself over and over. Everybody else still sees your screen as before.',
      },
    ],
  },
  {
    id: '2026-11-19-g',
    date: '2026-11-19',
    title: 'Be in a call from your laptop and your phone',
    changes: [
      {
        area: 'meetings',
        title: 'A second device no longer drops the first',
        body: 'Join a call from your phone while you are in it on your laptop, and both stay in. Everybody sees one of you: the count, raised hands, notes and attendance count you once, and your tiles say which is which, such as "Asha (phone)".',
      },
      {
        area: 'meetings',
        title: 'Camera only, or move the call',
        body: 'Joining from the second device asks how. Camera only adds a second angle, with that device\'s microphone and sound off so nothing echoes; its sound button turns the sound on and off again, in the corner window too. Use this device for everything moves the call over, and the other device leaves and says where it went.',
      },
    ],
  },
  {
    id: '2026-11-19-f',
    date: '2026-11-19',
    title: 'Backgrounds go on without freezing your video',
    changes: [
      {
        area: 'meetings',
        title: 'No more frozen video while a background goes on',
        body: 'Choosing a blur or a picture in a call no longer freezes your video for you or for others. Your camera keeps going as it is while the background gets ready, then switches over in one go. The menu now stays open and shows a preview of your camera with the background on, and the first background you choose comes on faster.',
        link: '/calls',
      },
    ],
  },
  {
    id: '2026-11-19-e',
    date: '2026-11-19',
    title: 'Find people and teams by typing',
    changes: [
      {
        area: 'meetings',
        title: 'Search when you invite people',
        body: 'Starting a call, scheduling a meeting or choosing who a stand-up is for, type a few letters of a name, an email, a company role or a team. Press Enter when only one person is left, or use the arrow keys, and whoever you picked stays at the top.',
      },
      {
        area: 'tasks',
        title: 'Search in every list of people',
        body: 'Assigning a task, adding people to it, filtering the board by person or team, and giving project access all have a search box now, so nobody has to scroll a long list to find somebody.',
      },
      {
        area: 'app',
        title: 'Teams are searchable too',
        body: 'Find a team by its name or by somebody on it, on Organization, in a stand-up and in every team filter. Escape clears what you typed before it closes anything.',
      },
    ],
  },
  {
    id: '2026-11-19-c',
    date: '2026-11-19',
    title: 'A fix for the camera warning in calls',
    changes: [
      {
        area: 'meetings',
        title: 'No false camera warning',
        body: 'The warning that TeamUp could not use your camera or microphone no longer shows while both work, and no longer appears when you close the screen-sharing picker. When something is wrong it says whether it is the camera or the microphone and why, goes away as soon as that device comes on, and can be dismissed.',
      },
    ],
  },
  {
    id: '2026-11-19-b',
    date: '2026-11-19',
    title: 'Noise cancellation in calls',
    changes: [
      {
        area: 'meetings',
        title: 'Background noise taken out of your microphone',
        body: 'Noise behind you, such as a fan, traffic or the hum of a room, is filtered out on your own device before anybody hears it, while your voice comes through. It is on unless you turn it off.',
      },
      {
        area: 'meetings',
        title: 'Where to switch it',
        body: 'Use the Noise cancellation switch on the screen before a call, or in the menu beside the microphone button during one. Your choice is kept for next time.',
      },
    ],
  },
  {
    id: '2026-11-19-a',
    date: '2026-11-19',
    title: 'A call that survives a refresh',
    changes: [
      {
        area: 'meetings',
        title: 'Refreshing the page keeps you in the call',
        body: 'Reload the page during a call and you go straight back in, with your microphone and camera as they were. The others do not see you leave.',
      },
      {
        area: 'meetings',
        title: 'Back no longer leaves the call',
        body: 'On a call, Back, or the back gesture on a phone, takes you to the page before with the call in the corner. Closing the tab asks first.',
      },
    ],
  },
  {
    id: '2026-11-18-f',
    date: '2026-11-18',
    title: 'Meeting notes on and off, and paused in a call',
    changes: [
      {
        area: 'meetings',
        title: 'Pause the notes in a call',
        body: 'Anybody in a call can pause the notes with the notebook button under the call, and resume them later. Everybody sees who paused them and when, nothing said while they are paused is written down, and the minutes say where the gap was.',
      },
      {
        area: 'meetings',
        title: 'Take notes, or not, from the start',
        body: 'Starting a call, scheduling a meeting or setting up a stand-up has a Take notes switch. Admins choose under Organization, Meeting notes whether notes are taken in every call or only when someone turns them on.',
      },
    ],
  },
  {
    id: '2026-11-18-e',
    date: '2026-11-18',
    title: 'Add people to a call',
    changes: [
      {
        area: 'meetings',
        title: 'Ring a colleague into the call you are in',
        body: 'In a call, press Add people at the top, tick the colleagues you want and press Ring. Their phone rings as for any call, it says who is already in it, and answering brings them straight in. While it rings you can cancel it, and if they decline or do not answer everyone in the call is told, while the call carries on. Guests, next to it, is still for people from outside the company.',
      },
    ],
  },
  {
    id: '2026-11-18-d',
    date: '2026-11-18',
    title: 'See who is talking, and raise your hand',
    changes: [
      {
        area: 'meetings',
        title: 'A microphone that moves when someone speaks',
        body: 'The microphone on each person in a call now shows three small bars that move with their voice, and your own microphone button moves with yours, so you can see you are being heard. If your system is set to reduce motion, the bars stay still and simply show who is speaking.',
      },
      {
        area: 'meetings',
        title: 'Raise your hand',
        body: 'Press the hand button in a call, or Ctrl+Shift+H, to raise your hand. Everyone sees it on your picture with your place in line, and the organizer can lower hands from the list at the top of the call. Your hand comes down by itself once you have been speaking for a few seconds.',
      },
    ],
  },
  {
    id: '2026-11-18-c',
    date: '2026-11-18',
    title: 'Check your camera and microphone before you join',
    changes: [
      {
        area: 'meetings',
        title: 'A screen before every video call and meeting',
        body: 'Pressing Join now shows your camera as others will see it, with your background on, and how loud your microphone is. Turn either on or off, pick another camera, microphone or speaker, play a test sound, and see who is already in before you go in. Ctrl+D and Ctrl+E work there too.',
        link: '/calls',
      },
      {
        area: 'meetings',
        title: 'Your last choice is kept',
        body: 'The next call starts with the microphone, camera and devices you joined with last time. A voice call still goes straight in, like a phone.',
      },
    ],
  },
  {
    id: '2026-11-18-b',
    date: '2026-11-18',
    title: 'Your company background in calls',
    changes: [
      {
        area: 'meetings',
        title: 'A company background with your name',
        body: 'Once an admin has put in the company backgrounds on Organization, Appearance, pick Company (dark) or Company (light) under Background in a call. It carries your own name and company role, and everyone sees it the right way round.',
      },
      {
        area: 'meetings',
        title: 'A pinned camera shown whole',
        body: 'Pinning somebody now shows their whole picture instead of cutting off its sides, so nothing at the edge of their background is lost.',
      },
    ],
  },
  {
    id: '2026-11-18-a',
    date: '2026-11-18',
    title: 'Keyboard shortcuts',
    changes: [
      {
        area: 'app',
        title: 'Use TeamUp from the keyboard',
        body: 'Press ? to see every shortcut. Ctrl+K searches people, channels, tasks and pages, / searches the page you are on, and G then a letter goes to a page: G C for chat, G T for tasks. Single keys can be turned off in Settings, Appearance.',
      },
      {
        area: 'meetings',
        title: 'Shortcuts in a call',
        body: 'Ctrl+D turns your microphone on or off, Ctrl+E your camera, Ctrl+Shift+S shares your screen and Ctrl+Alt+C opens the meeting chat. Hold Space to talk while you are muted.',
      },
      {
        area: 'tasks',
        title: 'Shortcuts for tasks and chat',
        body: 'C makes a new task, and on a task E edits it, A assigns it to you, S changes its status and M writes a comment. In chat, Alt with the arrow keys moves between conversations, and Alt+Shift with them between unread ones.',
      },
    ],
  },
  {
    id: '2026-11-17-b',
    date: '2026-11-17',
    title: 'Company roles, finding people, pasted screenshots and all your tasks',
    changes: [
      {
        area: 'app',
        title: 'Say what you do here',
        body: 'Add your company role, such as AI/ML Engineer, in Settings. Everyone sees it beside your name: among the members, in a conversation with you and on your tile in a call. An admin can set it from the member list too.',
        link: '/settings',
      },
      {
        area: 'app',
        title: 'Search the members',
        body: 'Find anybody on Organization by name, email, company role or team, and narrow the list to one team or one role. Press / to jump to the search.',
        link: '/organization',
      },
      {
        area: 'chat',
        title: 'Paste a screenshot',
        body: 'Take a screenshot and press Ctrl+V in a message or a task comment: it is attached, ready to send. Dropping a file on the box works too.',
      },
      {
        area: 'tasks',
        title: 'All of your tasks in one place',
        body: 'My tasks now shows everything that is yours: assigned to you, created by you and the ones you were added to, each marked so you know which. Filter by priority or by due date, and TeamUp remembers which of your tasks you last chose.',
        link: '/tasks?tab=board',
      },
    ],
  },
  {
    id: '2026-11-17-a',
    date: '2026-11-17',
    title: 'Team names, and tidier stand-ups and attendance',
    changes: [
      {
        area: 'app',
        title: 'A deleted team’s name is free again',
        body: 'Deleting a team and making another with the same name now works, and a name a team already has is refused with a message that says so.',
      },
      {
        area: 'meetings',
        title: 'Stand-up cards that fit a laptop',
        body: 'On a laptop screen, a stand-up’s name no longer squeezes to one word a line beside its buttons, and attendance times stay on one line.',
      },
    ],
  },
  {
    id: '2026-11-16-f',
    date: '2026-11-16',
    title: 'Field check-ins say where, in words',
    changes: [
      {
        area: 'meetings',
        title: 'The address with every check-in',
        body: 'A field work check-in now shows the address around you as well as the coordinates, prints both on the photo, and keeps the address for your manager and HR to read.',
      },
      {
        area: 'meetings',
        title: 'A camera that fills your phone',
        body: 'On a phone, checking in opens the camera full screen, with the shutter at the bottom and a button to switch to the front camera for a photo of yourself at the site.',
      },
    ],
  },
  {
    id: '2026-11-16-e',
    date: '2026-11-16',
    title: 'Meeting notes are for whoever is given them',
    changes: [
      {
        area: 'meetings',
        title: 'Meeting notes by permission',
        body: "Minutes and transcripts are for the owner, admins and whoever is given Read every meeting's minutes, or Read minutes of their meetings, under Roles. Nobody else sees meeting notes, or is sent them, even of a meeting they were in.",
      },
    ],
  },
  {
    id: '2026-11-16-d',
    date: '2026-11-16',
    title: 'Attendance: a window, cameras, field work, changes and export',
    changes: [
      {
        area: 'meetings',
        title: 'Attendance counts in a window',
        body: 'Each stand-up says when joining counts, by default from half an hour before the start to half an hour after: for 9:00, 8:30 to 9:30. Joining inside the window is present, and joining after it is absent, with when they came. Only somebody who reviews attendance marks a day late.',
      },
      {
        area: 'meetings',
        title: 'Only whoever is given it sees attendance',
        body: 'Attendance is for owners, admins and whoever has See attendance or Review attendance under Roles. Reviewers, and so owners and admins, can change anybody\'s day to present, late, absent, on leave or field work, with a note that is kept with their name.',
      },
      {
        area: 'meetings',
        title: 'A stand-up can require cameras',
        body: 'Turn on Camera must be on in a stand-up. Whoever joins and never turns their camera on is In review until somebody decides.',
      },
      {
        area: 'meetings',
        title: 'Check in from the field',
        body: "When your organization turns on field work, Calls offers Check in from the field: a photo taken in the app with the date, time and place printed on it, and a note. Today's stand-ups count you as in the field, not absent, and Field work lists every check-in with its photo and map.",
        link: '/field-work',
      },
      {
        area: 'meetings',
        title: 'Attendance as a spreadsheet',
        body: 'Every attendance page downloads as Excel or CSV: people down the side, days across, and totals.',
      },
    ],
  },
  {
    id: '2026-11-16-c',
    date: '2026-11-16',
    title: 'Nobody chases you on leave',
    changes: [
      {
        area: 'chat',
        title: 'A conversation says when somebody is back',
        body: 'Writing to somebody on leave, a note above the message box says they are on leave and the day they are back, so nobody waits for an answer.',
      },
      {
        area: 'meetings',
        title: 'Call tells you before it would not ring',
        body: 'Pressing Call for somebody on leave says so first and offers to write instead, and starting a call from Calls marks whoever is on leave beside their name.',
      },
    ],
  },
  {
    id: '2026-11-16-b',
    date: '2026-11-16',
    title: 'Leave on the calendar, and in your profile',
    changes: [
      {
        area: 'calendar',
        title: 'Leave and holidays are on the calendar',
        body: "Your leave, half days included, and the organization's holidays show on your calendar, in the all-day row of a day or week and on the day in a month. A manager opening somebody's calendar sees their leave too.",
        link: '/calendar',
      },
      {
        area: 'app',
        title: 'Leave moved to your profile',
        body: "Leave now opens from your profile menu (your picture, top right) and from Settings, not the sidebar. Administrators keep the holidays, and see everybody's leave, under Organization, Leave & holidays.",
        link: '/leave',
      },
    ],
  },
  {
    id: '2026-11-16-a',
    date: '2026-11-16',
    title: 'Forgot your password? Reset it yourself',
    changes: [
      {
        area: 'app',
        title: 'Reset a forgotten password by email',
        body: 'Forgot password? on the sign-in page emails you a link to choose a new one. It works once, for 30 minutes, signs you out everywhere, and you get an email saying the password was changed. If your organization has no email set up, its administrators are asked in the app to reset it for you.',
      },
    ],
  },
  {
    id: '2026-11-15-e',
    date: '2026-11-15',
    title: 'Stand-ups ring, and leave stays quiet',
    changes: [
      {
        area: 'meetings',
        title: 'A stand-up rings as it starts',
        body: 'When a stand-up starts, everybody it is for is rung, like a call, in the browser and on their phone. Join takes you straight in, and Not now just stops the ringing. Nobody already in it, in another call, on leave or on a holiday is rung.',
        link: '/calls',
      },
      {
        area: 'meetings',
        title: 'Nothing rings you on leave',
        body: 'A call to somebody on leave does not ring them. Whoever called is told they are on leave, and a note waits in your conversation for when you are back. Meeting reminders skip you on your leave days too.',
      },
    ],
  },
  {
    id: '2026-11-15-d',
    date: '2026-11-15',
    title: 'Leave and holidays count in attendance',
    changes: [
      {
        area: 'meetings',
        title: 'On leave is not absent',
        body: 'A stand-up\'s attendance now shows On leave for somebody away, a whole day or half of one, and Holiday on the organization\'s holidays. Leave added after the meeting says who added it and that it came afterwards.',
      },
      {
        area: 'calendar',
        title: 'Plan leave, for yourself or your team',
        body: 'Add leave under Leave, including days already gone. Managers can add or correct it for the people they manage, and they are told. Choosing On leave as your status records it too. Administrators keep the holidays there.',
        link: '/leave',
      },
    ],
  },
  {
    id: '2026-11-15-c',
    date: '2026-11-15',
    title: 'From research to a branch, in one task',
    changes: [
      {
        area: 'tasks',
        title: 'Move a task into a project',
        body: 'Research or a bug filed with no project can move into one once it is that project\'s work, from the Project box on the task. It takes the project\'s key, TASK-7 becoming PHO-31, and keeps its comments, history and files. Anything that named the old key still links to it.',
      },
      {
        area: 'code',
        title: 'Start the branch from the task',
        body: 'On a task in a project, Start development creates its branch on GitHub or Bitbucket and puts the task in progress. You need write access to the project to do it; without it, ask for write access from the same place.',
      },
    ],
  },
  {
    id: '2026-11-15-b',
    date: '2026-11-15',
    title: 'Meetings nobody joined show as missed',
    changes: [
      {
        area: 'meetings',
        title: 'A meeting nobody joined says "Missed"',
        body: 'Once a scheduled meeting is over and nobody joined it, it shows as Missed, with no Join button. A 30-minute meeting at 5:00 is missed from 5:30; until then, whoever is late can still start it. The organizer can move it to a new time from the calendar, and the Missed filter on Calls lists them.',
        link: '/calls',
      },
    ],
  },
  {
    id: '2026-11-15',
    date: '2026-11-15',
    title: 'Drag tasks across the board',
    changes: [
      {
        area: 'tasks',
        title: 'Drag a card to change its status',
        body: 'On the Board, pick a card up and drop it on another column: To Do, In Progress, In Review, Blocked or Done. On a phone, hold the card for a moment, then drop it on one of the column names at the top. With a keyboard, press Space on a card, move it with the left and right arrows, and press Space again.',
        link: '/tasks?tab=board',
      },
      {
        area: 'app',
        title: 'Easier on a phone',
        body: 'Search is in the header on a phone too. The sections of Organization and Settings scroll to the one you are on, and team buttons no longer run off the screen. The calendar names your time zone in words, and removing a member or deleting a team now asks first.',
      },
    ],
  },
  {
    id: '2026-11-14-b',
    date: '2026-11-14',
    title: 'Stand-ups for your team',
    changes: [
      {
        area: 'meetings',
        title: 'A standing meeting for one team',
        body: 'A standing meeting can now be for chosen teams and people instead of everybody, and a team\'s manager can make one for their own team. Only the people it is for see it, on Calls and in their calendar, and only they are counted in its attendance. Somebody joining the team later is in it at once. Anybody else with the link knocks, and somebody in the team can let them in for that day.',
        link: '/calls',
      },
    ],
  },
  {
    id: '2026-11-14',
    date: '2026-11-14',
    title: 'See how the server is doing',
    changes: [
      {
        area: 'app',
        title: 'A System page for administrators',
        body: 'Organization, then System, shows how hard the server is working, updated every few seconds: processors, memory and disk, who is online, calls in progress and the biggest one, how quickly TeamUp answers, and when the last backup ran. Charts show the last 24 hours, and anything close to a limit, such as a full disk, a meeting near the size the server carries well or a missed backup, is called out at the top.',
      },
    ],
  },
  {
    id: '2026-11-13-b',
    date: '2026-11-13',
    title: 'Faster when everybody is busy',
    changes: [
      {
        area: 'chat',
        title: 'Conversations open quicker',
        body: 'Opening a conversation, and searching your messages, ask far less of the server, so both stay quick at the busiest time of day, even in a channel with the whole company in it.',
      },
      {
        area: 'meetings',
        title: 'Big offices fit',
        body: 'Everybody in an office shares one internet address, and TeamUp used to turn away the 101st person in a meeting or the app from the same office. An office of a thousand now fits.',
      },
      {
        area: 'meetings',
        title: 'Big meetings stay smooth',
        body: 'In a meeting, each person now receives only the cameras on their screen, at the size they are shown, and quality follows their connection. A meeting of 50 with every camera on needs about 3 Mbit/s each instead of most of a home connection, and a shared screen still comes through sharp.',
      },
      {
        area: 'meetings',
        title: 'Minutes keep up with busy days',
        body: 'When speech to text or the AI writing the minutes is busy, TeamUp waits its turn and asks again instead of losing what was said, so many meetings at once all get their minutes. The note-taker also listens to the meeting without taking its video, which leaves more room for everybody else.',
      },
    ],
  },
  {
    id: '2026-11-13',
    date: '2026-11-13',
    title: 'A safer TeamUp',
    changes: [
      {
        area: 'app',
        title: 'Harder to break into',
        body: 'After ten wrong passwords, signing in to that account waits 15 minutes. Changing your password signs you out everywhere at once, including anything still open.',
      },
      {
        area: 'chat',
        title: 'Deleted means deleted',
        body: 'Deleting a message deletes the files sent with it too, so they no longer turn up in the conversation’s files or in a search.',
      },
      {
        area: 'chat',
        title: 'Announcements are for administrators',
        body: 'Only people who administer channels can make an announcement channel, since everybody is in it and hears each post. In a direct message, neither person can remove the other or delete what they wrote.',
      },
      {
        area: 'app',
        title: 'Files open safely',
        body: 'Pictures, sound, video and PDFs open in place as before. Any other file downloads instead of opening in the browser.',
      },
      {
        area: 'app',
        title: 'Limits nobody working will meet',
        body: 'Sending, inviting, uploading, searching and the like now have limits far above what a person does, so a script or a stolen session cannot flood everybody. If you ever hit one, TeamUp says how long to wait.',
      },
      {
        area: 'chat',
        title: 'Links say where they really go',
        body: 'A link whose words look like one address but which leads to another now shows the real address beside it, so a message cannot dress one site up as another.',
      },
      {
        area: 'app',
        title: 'Signing out leaves nothing behind',
        body: 'However you are signed out, by choice, by a password change or because your session ended, TeamUp clears what it kept on that device. Sharing into TeamUp from another website is refused, and anything shared in a link says it came from outside.',
      },
    ],
  },
  {
    id: '2026-11-12-e',
    date: '2026-11-12',
    title: 'Formatted messages, shared in and out',
    changes: [
      {
        area: 'chat',
        title: 'Format what you write',
        body: 'Shift+Enter starts a new line. Write *bold*, _italic_, ~struck~ or `code`, start lines with - or 1. for a list or > for a quote, or use the T button by the message box. Ctrl+B and Ctrl+I work too.',
        link: '/chat',
      },
      {
        area: 'chat',
        title: 'Pasting keeps the formatting',
        body: 'Text pasted from Google Docs, Word, an email or a web page keeps its bold, italics, lists and links.',
      },
      {
        area: 'chat',
        title: 'Copy or share a message',
        body: 'Copy text in a message’s menu copies it with its formatting, ready for a document, an email, WhatsApp or Slack. On a phone, Share to another app opens the share sheet.',
      },
      {
        area: 'meetings',
        title: 'Share the minutes',
        body: 'On a meeting’s minutes, Send to a conversation posts them in TeamUp as a formatted message, Copy takes them to a document or another app, and Share opens your phone’s share sheet.',
        link: '/meeting-notes',
      },
      {
        area: 'app',
        title: 'Share into TeamUp from other apps',
        body: 'With TeamUp installed on your phone, Share in another app offers TeamUp. Choose one or more conversations, or somebody for a new chat, and it goes there with its photos and files.',
      },
    ],
  },
  {
    id: '2026-11-12-d',
    date: '2026-11-12',
    title: 'See who is typing',
    changes: [
      {
        area: 'chat',
        title: 'Who is typing',
        body: 'While somebody writes in a conversation you have open, a line under the message box says so, such as “Alice is typing…”. It goes when they send, clear what they wrote, or stop for a few seconds.',
        link: '/chat',
      },
    ],
  },
  {
    id: '2026-11-12-c',
    date: '2026-11-12',
    title: 'A call window you can resize',
    changes: [
      {
        area: 'meetings',
        title: 'Make the minimised call bigger or smaller',
        body: 'Drag the arrow in the top left corner of a minimised call to resize it; the people in it grow and shrink with it, and it keeps that size next time on that device.',
      },
      {
        area: 'meetings',
        title: 'Move it with a finger',
        body: 'On a phone, put a finger anywhere on the minimised call and drag it where you want it. It stays on the screen, even when you turn the phone.',
      },
    ],
  },
  {
    id: '2026-11-12-b',
    date: '2026-11-12',
    title: 'Meeting chat in bubbles, and two fixes',
    changes: [
      {
        area: 'meetings',
        title: 'Every message in its own bubble',
        body: 'Messages in a meeting’s chat each sit in their own bubble with the time they were sent, so several in a row from one person are easy to tell apart. Yours are on the right.',
        link: '/calls',
      },
      {
        area: 'meetings',
        title: 'A phone stops ringing for good',
        body: 'When a caller hangs up just as your phone was about to ring again, it no longer starts ringing a moment later for a call that is over.',
      },
      {
        area: 'chat',
        title: 'Edit puts you straight in the box',
        body: 'Choosing Edit on one of your messages puts the cursor in the edit box, so you can start typing at once.',
      },
    ],
  },
  {
    id: '2026-11-12',
    date: '2026-11-12',
    title: 'Chat inside meetings, and tidier tasks',
    changes: [
      {
        area: 'meetings',
        title: 'Chat inside every meeting',
        body: 'The speech-bubble button in a call opens a chat for everyone in it, guests included. Somebody who joins late reads what came before, and a new message shows over the video when the chat is closed. Afterwards the chat stays in the call log, and the minutes include it.',
        link: '/calls',
      },
      {
        area: 'tasks',
        title: 'Labels you can make',
        body: 'Type a name in a task’s Labels card, such as bug or frontend, and press Enter. Labels your organization already has are offered as you type, and the Board can show only the tasks with one label.',
        link: '/tasks?tab=board',
      },
      {
        area: 'tasks',
        title: 'Long tasks stay short',
        body: 'A task’s history, comments, pull requests and commits show the latest few, with Show more for the rest.',
      },
      {
        area: 'app',
        title: 'What’s new',
        body: 'This page. It opens by itself once after each update, and you can find it again from your picture in the top corner.',
      },
    ],
  },
  {
    id: '2026-11-11',
    date: '2026-11-11',
    title: 'Task news, busy callers and meeting minutes',
    changes: [
      {
        area: 'tasks',
        title: 'Hear about your tasks',
        body: 'Whoever a task is assigned to, whoever made it and anybody added to it are told, with a sound, when it changes or somebody comments. Tasks shows a count, and each task card a dot, until you have looked.',
        link: '/tasks',
      },
      {
        area: 'calendar',
        title: 'Tasks on the calendar',
        body: 'Tasks with a due date show on that day in your calendar.',
        link: '/calendar',
      },
      {
        area: 'meetings',
        title: 'Calling somebody who is busy',
        body: 'Somebody already in a call or meeting is not rung; you are told they are busy. Missed and declined calls have their own marks in your calls list.',
      },
      {
        area: 'meetings',
        title: 'Meeting minutes',
        body: 'The note-taker starts once two people are in a meeting together, and the minutes are written reliably again.',
        link: '/meeting-notes',
      },
      {
        area: 'code',
        title: 'Tasks follow pull requests',
        body: 'A new pull request for a finished task moves it back to In progress, and merging it moves it to Done again.',
      },
      {
        area: 'chat',
        title: 'Replies and files',
        body: 'Replies in a thread show two ticks once read, and files on a task’s comments download properly.',
      },
    ],
  },
  {
    id: '2026-11-10',
    date: '2026-11-10',
    title: 'Projects, GitHub and Bitbucket',
    changes: [
      {
        area: 'code',
        title: 'Projects with their code',
        body: 'A project can be linked to GitHub or Bitbucket repositories. Each task gets a key such as TEA-2, and a branch, commit or pull request that mentions it shows on the task and moves it along the board.',
        link: '/projects',
      },
      {
        area: 'calendar',
        title: 'Google Calendar',
        body: 'Connect your Google Calendar from the Calendar page to see both side by side.',
        link: '/calendar',
      },
      {
        area: 'tasks',
        title: 'Mentions and pictures',
        body: 'Mention people in a task’s comments with @, and everybody’s picture shows wherever their name does.',
      },
    ],
  },
];

/** The newest entry: what somebody has to have seen for What's new to stay closed. */
export const LATEST = RELEASES[0].id;

/** The entries somebody has not seen, newest first: all of them for somebody who has seen none. */
export function unseen(seen: string | null | undefined): Release[] {
  if (!seen) return RELEASES.slice(0, 1);
  return RELEASES.filter((r) => r.id > seen);
}

/**
 * The entries as a server shows them. Without TeamUp Mail nothing about it is
 * told, and an entry left with nothing to say is dropped.
 */
export function forServer(releases: Release[], features: { mail: boolean }): Release[] {
  if (features.mail) return releases;
  return releases
    .map((r) => ({
      ...r,
      title: r.titleWithoutMail ?? r.title,
      changes: r.changes
        .filter((c) => c.area !== 'mail' && c.needs !== 'mail')
        .map((c) => (c.bodyWithoutMail ? { ...c, body: c.bodyWithoutMail } : c)),
    }))
    .filter((r) => r.changes.length > 0);
}
