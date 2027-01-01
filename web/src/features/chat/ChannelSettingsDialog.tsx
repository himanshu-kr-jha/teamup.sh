import { useCallback, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Pencil, UserPlus, X } from 'lucide-react';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/shared/components/ui/dialog';
import { Button } from '@/shared/components/ui/button';
import { Badge } from '@/shared/components/ui/badge';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/shared/components/ui/tabs';
import { FormDialog } from '@/shared/components/FormDialog';
import { PersonAvatar } from '@/shared/components/UserAvatar';
import { PeoplePicker, addEach, addLabel } from '@/shared/components/PeoplePicker';
import { usePeopleDirectory } from '@/shared/components/search/directory';
import { NoMatch, useBrowseSearch } from '@/shared/components/search/listKeys';
import { personFacts } from '@/shared/utils/peopleSearch';
import { channelsApi, filesApi, orgApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { AttachmentChip } from '@/features/files/AttachmentChip';
import { ImageGallery } from '@/features/files/ImageGallery';
import { formatRelativeTime } from '@/shared/utils/cn';
import { useAuth } from '@/features/auth/AuthProvider';
import { PERMS, can } from '@/shared/permissions';
import { FeedsTab } from '@/features/feeds/FeedsTab';
import { ChannelNameField } from './ChannelNameField';
import { channelNameProblem, finishChannelName, hasOwnName } from './channelName';

/**
 * The settings button in the channel header did nothing at all, so there was no
 * way to see who was in a channel, add anybody to a private one, or find a file
 * somebody had shared earlier. There was not even a route to list members.
 */
export function ChannelSettingsDialog({
  channel,
  onOpenChange,
}: {
  channel: { id: string; name?: string; type?: string } | null;
  onOpenChange: (open: boolean) => void;
}) {
  const channelId = channel?.id;
  const toast = useToast();
  const queryClient = useQueryClient();
  const [adding, setAdding] = useState(false);
  const [picked, setPicked] = useState<string[]>([]);
  const [renaming, setRenaming] = useState(false);
  const [newName, setNewName] = useState('');

  const { data: membersData, isLoading: membersLoading } = useQuery({
    queryKey: ['channel-members', channelId],
    queryFn: () => channelsApi.listMembers(channelId!),
    enabled: !!channelId,
  });
  const { data: mediaData, isLoading: mediaLoading } = useQuery({
    queryKey: ['attachments', channelId],
    queryFn: () => filesApi.list('chat', channelId!),
    enabled: !!channelId,
  });
  const { data: usersData } = useQuery({
    queryKey: ['users'],
    queryFn: () => orgApi.listUsers(),
    enabled: !!channelId,
  });

  const members = useMemo(() => membersData?.data ?? [], [membersData]);
  const directory = usePeopleDirectory();
  const memberFacts = useCallback(
    (m: any) => personFacts({ name: m.name ?? '', email: m.email, jobTitle: directory.about(m.userId)?.jobTitle, teams: directory.about(m.userId)?.teams }),
    [directory]
  );
  const memberSearch = useBrowseSearch(members, memberFacts);
  const { user } = useAuth();
  // What the server lets this person do: a channel's owners and admins manage
  // its members, and so does whoever administers every channel. A direct
  // message is the two people in it, and neither manages the other.
  const mine = members.find((m: any) => m.userId === user?.id);
  const managesMembers =
    can(user, PERMS.channelsAll) || (channel?.type !== 'dm' && (mine?.role === 'owner' || mine?.role === 'admin'));
  // A file its sender removed has nothing left to show among what was shared.
  const media = (mediaData?.data ?? []).filter((a: { removed?: boolean }) => !a.removed);
  const orgUsers = usersData?.data ?? [];
  // Feeds post events from build and deploy tools into a channel; those who
  // manage the channel manage them. A conversation with a person, or a feed's
  // own read-only one, takes none.
  const managesFeeds = managesMembers && channel?.type !== 'dm' && channel?.type !== 'feed';
  // A channel's name is chosen by people; a conversation with a person or a
  // feed is named after them, so it has none to change.
  const renames = managesMembers && hasOwnName(channel?.type);
  const finalName = finishChannelName(newName);
  const renameProblem = channelNameProblem(newName);
  // A file says only who uploaded it; the viewer names them beside the picture.
  const uploader = (id: string | undefined) =>
    members.find((m: any) => m.userId === id)?.name ?? orgUsers.find((u: any) => u.id === id)?.name;
  const candidates = orgUsers.filter((u: any) => !members.some((m: any) => m.userId === u.id));

  const refreshMembers = () =>
    queryClient.invalidateQueries({ queryKey: ['channel-members', channelId] });

  const remove = async (userId: string) => {
    try {
      await channelsApi.removeMember(channelId!, userId);
      refreshMembers();
      queryClient.invalidateQueries({ queryKey: ['channels'] });
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not remove them from this channel.'));
    }
  };

  return (
    <>
      <Dialog open={!!channel} onOpenChange={onOpenChange}>
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <div className="flex min-w-0 items-center gap-1 pr-6">
              <DialogTitle className="min-w-0 truncate">{channel?.name ?? 'Channel'}</DialogTitle>
              {renames && (
                <Button
                  type="button"
                  size="icon"
                  variant="ghost"
                  className="h-8 w-8 shrink-0 text-muted-foreground hover:text-foreground"
                  aria-label="Rename the channel"
                  title="Rename the channel"
                  onClick={() => {
                    setNewName(channel?.name ?? '');
                    setRenaming(true);
                  }}
                >
                  <Pencil className="h-4 w-4" aria-hidden="true" />
                </Button>
              )}
            </div>
            <DialogDescription>
              {channel?.type === 'announcement'
                ? 'Everyone in the organization sees this channel. Only administrators can post.'
                : channel?.type === 'public'
                  ? 'Everyone in the organization can read and post here.'
                  : 'Only the people listed here can read and post.'}
            </DialogDescription>
          </DialogHeader>

          <Tabs defaultValue="members">
            <TabsList className="w-full">
              <TabsTrigger value="members" className="flex-1">
                Members{members.length ? ` (${members.length})` : ''}
              </TabsTrigger>
              <TabsTrigger value="media" className="flex-1">Recent files</TabsTrigger>
              {managesFeeds && <TabsTrigger value="feeds" className="flex-1">Feeds</TabsTrigger>}
            </TabsList>

            <TabsContent value="members" className="space-y-3">
              {managesMembers && (
                <Button size="sm" variant="outline" className="w-full" onClick={() => setAdding(true)}>
                  <UserPlus className="mr-2 h-4 w-4" />
                  Add members
                </Button>
              )}
              {membersLoading && <p className="text-sm text-muted-foreground">Loading members…</p>}
              {!membersLoading && members.length === 0 && (
                <p className="text-sm text-muted-foreground">Nobody is in this channel yet.</p>
              )}
              {memberSearch.box('Search members')}
              {memberSearch.none && <NoMatch query={memberSearch.query} />}
              <ul className="max-h-72 space-y-1 overflow-y-auto">
                {memberSearch.shown.map((m: any) => (
                  <li key={m.userId} className="flex items-center gap-3 rounded-md p-2 hover:bg-accent">
                    <PersonAvatar userId={m.userId} name={m.name} src={m.avatarUrl} fallbackClassName="bg-primary/10 font-medium text-primary" />
                    <div className="min-w-0 flex-1">
                      <p className="truncate text-sm font-medium">{m.name}</p>
                      <p className="truncate text-xs text-muted-foreground">{m.email}</p>
                    </div>
                    {m.role !== 'member' && <Badge variant="secondary">{m.role}</Badge>}
                    {/* Anybody may leave a channel; only those who manage it remove others.
                        A finger's worth of target, not the width of one character. */}
                    {(m.userId === user?.id ? channel?.type !== 'dm' : managesMembers) && (
                      <button
                        onClick={() => remove(m.userId)}
                        aria-label={`Remove ${m.name}`}
                        className="-my-1 -mr-1 flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-muted-foreground hover:bg-background hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      >
                        <X className="h-4 w-4" aria-hidden="true" />
                      </button>
                    )}
                  </li>
                ))}
              </ul>
            </TabsContent>

            <TabsContent value="media" className="space-y-2">
              {mediaLoading && <p className="text-sm text-muted-foreground">Loading files…</p>}
              {!mediaLoading && media.length === 0 && (
                <p className="text-sm text-muted-foreground">Nothing has been shared here yet.</p>
              )}
              {/* The channel's pictures, stepped through in one viewer as listed. */}
              <ImageGallery>
                <ul className="max-h-72 space-y-2 overflow-y-auto">
                  {media.map((a: any) => (
                    <li key={a.id} className="flex items-center justify-between gap-2">
                      <AttachmentChip
                        attachment={a}
                        from={{ name: a.userName ?? uploader(a.uploadedBy), at: a.createdAt, mine: a.uploadedBy === user?.id }}
                      />
                      <span className="shrink-0 text-xs text-muted-foreground">
                        {a.createdAt ? formatRelativeTime(a.createdAt) : null}
                      </span>
                    </li>
                  ))}
                </ul>
              </ImageGallery>
            </TabsContent>

            {managesFeeds && channel && (
              <TabsContent value="feeds">
                <FeedsTab channel={{ id: channel.id, name: channel.name }} />
              </TabsContent>
            )}
          </Tabs>
        </DialogContent>
      </Dialog>

      <FormDialog
        open={renaming}
        onOpenChange={setRenaming}
        title="Rename channel"
        description="Use lowercase letters, numbers and hyphens. Everyone in the channel sees the new name."
        submitLabel="Rename"
        disabledReason={
          renameProblem ||
          (!finalName ? 'Give the channel a name' : finalName === channel?.name ? 'That is its name now' : undefined)
        }
        onSubmit={async () => {
          await channelsApi.update(channelId!, { name: finalName });
          await queryClient.invalidateQueries({ queryKey: ['channels'] });
          toast.success(`Renamed to #${finalName}.`);
        }}
      >
        <ChannelNameField value={newName} onChange={setNewName} outcome="Will be renamed to" autoFocus />
      </FormDialog>

      <FormDialog
        open={adding}
        onOpenChange={(o) => {
          if (!o) setPicked([]);
          setAdding(o);
        }}
        title="Add members"
        description="Tick everyone to add. They will each be notified that you added them."
        submitLabel={addLabel(picked.length, 'Add member', (n) => `Add ${n} members`)}
        disabledReason={picked.length === 0 ? 'Choose somebody to add.' : undefined}
        onSubmit={async () => {
          try {
            await addEach(
              picked,
              (id) => channelsApi.addMember(channelId!, id),
              (id) => candidates.find((u: any) => u.id === id)?.name ?? 'somebody',
              setPicked
            );
            setPicked([]);
          } finally {
            refreshMembers();
            queryClient.invalidateQueries({ queryKey: ['channels'] });
          }
        }}
      >
        <PeoplePicker
          people={candidates.map((u: any) => ({ id: u.id, name: u.name, email: u.email, avatarUrl: u.avatarUrl }))}
          selected={picked}
          onChange={setPicked}
          empty="Everybody in the organization is already in this channel."
          autoFocus
        />
      </FormDialog>
    </>
  );
}
