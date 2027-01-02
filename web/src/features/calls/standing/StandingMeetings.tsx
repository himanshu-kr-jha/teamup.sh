import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Link, useNavigate } from 'react-router-dom';
import { Archive, CalendarClock, Camera, ClipboardList, LoaderCircle, MessagesSquare, Pencil, Plus, UsersRound, Video } from 'lucide-react';
import { Badge } from '@teamup/ui/badge';
import { Button } from '@teamup/ui/button';
import { Card, CardContent } from '@teamup/ui/card';
import { EmptyState } from '@teamup/ui/empty-state';
import { SkeletonRows } from '@teamup/ui/skeleton';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@teamup/ui/dialog';
import { standingApi } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@teamup/ui/use-toast';
import { useAuth } from '@/features/auth/AuthProvider';
import { PERMS, can } from '@/shared/permissions';
import { FieldWorkBar } from './FieldWork';
import { StandingMeetingDialog } from './StandingMeetingDialog';
import { describeAudience, describeSchedule, takesAttendance, writesDrafts, type StandingMeeting } from './standing';

/**
 * Goes to the screen before today's room of a standing meeting
 * (StandingPreJoinPage). Nothing is opened until Join is pressed there: opening
 * the day's room starts it and counts towards attendance. Shared with the calendar.
 */
export function useJoinStanding() {
  const navigate = useNavigate();
  const joinStanding = async (id: string) => {
    navigate(`/calls/standing/${id}/join`);
  };
  return { joinStanding, joining: null as string | null };
}

/**
 * The Stand-ups tab of Meetings: the standing meetings, each a room for a
 * meeting held on set days, on a page of their own (owner, 2 January 2027).
 * They were at the top of Past calls, where they were hard to find.
 */
export function StandupsPage() {
  const { user } = useAuth();
  // Attendance is for owners, admins and whoever is given it (16 November).
  const seesAttendance = can(user, PERMS.attendance) || can(user, PERMS.attendanceView) || can(user, PERMS.meetingsAll);
  const queryClient = useQueryClient();
  const toast = useToast();
  const { joinStanding, joining } = useJoinStanding();

  // Each meeting says whether you are in it and may change it; the list says
  // whether you may make one (an admin, or a team's manager).
  const { data, error, isPending, refetch } = useQuery({
    queryKey: ['standing-meetings', 'with-rights'],
    queryFn: () => standingApi.listWithRights(),
    staleTime: 30_000,
  });
  const canCreate = !!data?.canCreate;

  const [editing, setEditing] = useState<StandingMeeting | null>(null);
  const [creating, setCreating] = useState(false);
  const [archiving, setArchiving] = useState<StandingMeeting | null>(null);
  const [busyArchiving, setBusyArchiving] = useState(false);

  const meetings = data?.meetings ?? [];

  const archive = async () => {
    if (!archiving) return;
    setBusyArchiving(true);
    try {
      await standingApi.archive(archiving.id);
      await queryClient.invalidateQueries({ queryKey: ['standing-meetings'] });
      await queryClient.invalidateQueries({ queryKey: ['calendar'] });
      toast.success(
        takesAttendance(archiving) ? `${archiving.name} was archived. Its attendance is kept.` : `${archiving.name} was archived.`
      );
      setArchiving(null);
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not archive that meeting.'));
    } finally {
      setBusyArchiving(false);
    }
  };

  const newButton = (variant: 'default' | 'outline') => (
    <Button variant={variant} size="sm" onClick={() => setCreating(true)}>
      <Plus className="mr-1 h-4 w-4" aria-hidden="true" />
      New stand-up
    </Button>
  );

  return (
    <div className="h-full overflow-y-auto">
      <section aria-labelledby="standupsHeading" className="mx-auto max-w-4xl space-y-4 p-3 md:p-6">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0">
            <h2 id="standupsHeading" className="text-large font-semibold">
              Stand-ups
            </h2>
            <p className="text-small text-muted-foreground">
              Rooms for meetings held on set days, such as the morning scrum. Whoever one is for is rung when it starts.
            </p>
          </div>
          {canCreate && meetings.length > 0 && newButton('default')}
        </div>

        {/* Whoever a stand-up that takes attendance is for may be out in the field instead. */}
        {meetings.some((m) => m.inAudience && takesAttendance(m)) && <FieldWorkBar />}

        {isPending ? (
          <SkeletonRows rows={3} label="Loading stand-ups" />
        ) : error ? (
          <div role="alert" className="flex flex-wrap items-center gap-3 rounded-lg border border-border px-3 py-2 text-small">
            {apiErrorMessage(error, 'Could not load stand-ups.')}
            <Button variant="outline" size="sm" onClick={() => refetch()}>
              Try again
            </Button>
          </div>
        ) : meetings.length === 0 ? (
          <EmptyState icon={<CalendarClock />} title="No stand-ups yet" actions={canCreate ? newButton('default') : undefined}>
            A stand-up is one room for a meeting held on set days, such as the morning scrum: everybody it is for is rung when it
            starts and joins the same room, and attendance can be taken.{' '}
            {canCreate ? 'Make one for everybody or for your team.' : 'An admin or your team’s manager sets them up.'}
          </EmptyState>
        ) : (
          <ul className="grid gap-2" aria-label="Stand-ups">
            {meetings.map((meeting) => {
              const attendance = takesAttendance(meeting);
              return (
                <li key={meeting.id}>
                  <Card data-testid="standing-card">
                    <CardContent className="flex flex-col gap-3 p-3 sm:flex-row sm:items-center md:p-4">
                      <div className="min-w-0 flex-1 space-y-1">
                        <h3 className="break-anywhere text-body font-semibold">{meeting.name}</h3>
                        <p className="text-small text-muted-foreground">{describeSchedule(meeting)}</p>
                        <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
                          <p
                            className="flex items-center gap-1 text-caption text-muted-foreground"
                            data-testid="standing-audience"
                          >
                            <UsersRound className="h-3.5 w-3.5 shrink-0" aria-hidden="true" />
                            <span className="break-anywhere">
                              For {describeAudience(meeting.audience).replace(/^Everybody$/, 'everybody')}
                            </span>
                          </p>
                          {attendance && (
                            <span className="flex flex-wrap gap-1">
                              <Badge variant="secondary" data-testid="attendance-badge">
                                <ClipboardList aria-hidden="true" />
                                Takes attendance
                              </Badge>
                              {meeting.cameraRequired && (
                                <Badge variant="secondary">
                                  <Camera aria-hidden="true" />
                                  Camera on
                                </Badge>
                              )}
                            </span>
                          )}
                        </div>
                      </div>
                      <div className="flex shrink-0 flex-wrap items-center gap-1">
                        {meeting.canManage && (
                          <>
                            <Button
                              variant="ghost"
                              size="icon"
                              className="h-9 w-9"
                              aria-label={`Edit ${meeting.name}`}
                              title="Edit"
                              onClick={() => setEditing(meeting)}
                            >
                              <Pencil className="h-4 w-4" />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon"
                              className="h-9 w-9"
                              aria-label={`Archive ${meeting.name}`}
                              title="Archive"
                              onClick={() => setArchiving(meeting)}
                            >
                              <Archive className="h-4 w-4" />
                            </Button>
                          </>
                        )}
                        {/* Each day's drafted updates, yours and the team's (Idea 14). */}
                        {writesDrafts(meeting) && (meeting.inAudience !== false || meeting.canManage) && (
                          <Button variant="outline" size="sm" asChild>
                            <Link to={`/meetings/standups/${meeting.id}`} aria-label={`Updates for ${meeting.name}`}>
                              <MessagesSquare className="mr-1 h-4 w-4" aria-hidden="true" />
                              Updates
                            </Link>
                          </Button>
                        )}
                        {seesAttendance && attendance && (
                          <Button variant="outline" size="sm" asChild>
                            <Link to={`/calls/standing/${meeting.id}/attendance`} aria-label={`Attendance for ${meeting.name}`}>
                              <ClipboardList className="mr-1 h-4 w-4" aria-hidden="true" />
                              Attendance
                            </Link>
                          </Button>
                        )}
                        {meeting.inAudience !== false ? (
                          <Button
                            size="sm"
                            disabled={joining === meeting.id}
                            aria-label={`Join ${meeting.name}`}
                            onClick={() => void joinStanding(meeting.id)}
                          >
                            {joining === meeting.id ? (
                              <LoaderCircle className="mr-1 h-4 w-4 animate-spin" aria-hidden="true" />
                            ) : (
                              <Video className="mr-1 h-4 w-4" aria-hidden="true" />
                            )}
                            Join
                          </Button>
                        ) : (
                          // An admin sees every meeting to look after it, but rank is not a
                          // way into somebody else's: they knock like anybody.
                          <span className="px-1 text-caption text-muted-foreground">Not one of yours</span>
                        )}
                      </div>
                    </CardContent>
                  </Card>
                </li>
              );
            })}
          </ul>
        )}

        <StandingMeetingDialog
          open={creating || !!editing}
          meeting={editing}
          onOpenChange={(open) => {
            if (!open) {
              setCreating(false);
              setEditing(null);
            }
          }}
        />

        <Dialog open={!!archiving} onOpenChange={(open) => !open && setArchiving(null)}>
          <DialogContent className="max-w-sm">
            <DialogHeader>
              <DialogTitle>Archive {archiving?.name}?</DialogTitle>
              <DialogDescription>
                The room goes away for everybody and it leaves their calendars.
                {archiving && takesAttendance(archiving) ? ' Attendance already saved is kept.' : ''}
              </DialogDescription>
            </DialogHeader>
            <DialogFooter className="gap-2">
              <Button variant="outline" onClick={() => setArchiving(null)} disabled={busyArchiving}>
                Keep it
              </Button>
              <Button variant="destructive" onClick={archive} disabled={busyArchiving}>
                {busyArchiving && <LoaderCircle className="mr-2 h-4 w-4 animate-spin" aria-hidden="true" />}
                Archive
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>
      </section>
    </div>
  );
}
