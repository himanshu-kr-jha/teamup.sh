import { useId } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Label } from '@/shared/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/shared/components/ui/select';
import { useToast } from '@/shared/hooks/useToast';
import { MAIL_KEYS, mailError, mailReadApi, useHasMailbox, type NotifyLevel } from './readApi';

/** What each level is called on Settings; the order is the spec's. */
export const NOTIFY_LEVELS: Array<{ value: NotifyLevel; label: string }> = [
  { value: 'all', label: 'All new mail' },
  { value: 'inside', label: 'Mail from inside the organization' },
  { value: 'none', label: 'None' },
];

/**
 * Settings, Notifications, Mail: which new mail interrupts you. Spam never
 * does, and new mail is not in the bell's list: the Mail page is its list.
 */
export function MailNotifySettings() {
  const has = useHasMailbox();
  const id = useId();
  const client = useQueryClient();
  const toast = useToast();
  const { data } = useQuery({ queryKey: MAIL_KEYS.prefs, queryFn: mailReadApi.prefs, enabled: has });
  const save = useMutation({
    mutationFn: (level: NotifyLevel) => mailReadApi.setLevel(level),
    onSuccess: () => {
      toast.success('Saved.');
    },
    onError: (err) => toast.error(mailError(err, 'Could not save that.')),
    onSettled: () => void client.invalidateQueries({ queryKey: MAIL_KEYS.prefs }),
  });
  if (!has) return null;

  return (
    <Card data-testid="mail-notify-settings">
      <CardHeader>
        <CardTitle>Mail</CardTitle>
      </CardHeader>
      <CardContent className="space-y-3">
        <div className="space-y-2">
          <Label htmlFor={id}>Tell me about</Label>
          <Select
            value={data?.level ?? 'inside'}
            disabled={!data || save.isPending}
            onValueChange={(v) => save.mutate(v as NotifyLevel)}
          >
            <SelectTrigger id={id} className="max-w-sm">
              <SelectValue placeholder="Choose" />
            </SelectTrigger>
            <SelectContent>
              {NOTIFY_LEVELS.map((l) => (
                <SelectItem key={l.value} value={l.value}>
                  {l.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <p className="text-sm text-muted-foreground">
          A notification names the sender and the subject, and opens the conversation. Spam never notifies, and new mail
          does not appear in the bell: the Mail page is its list.
        </p>
      </CardContent>
    </Card>
  );
}
