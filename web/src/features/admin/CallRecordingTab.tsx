import { useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { LoaderCircle, Video } from 'lucide-react';
import { Card, CardContent, CardHeader, CardTitle } from '@/shared/components/ui/card';
import { Label } from '@/shared/components/ui/label';
import { Switch } from '@/shared/components/ui/switch';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/shared/components/ui/select';
import { callsApi, type RecordingSettings } from '@/shared/api/client';
import { apiErrorMessage } from '@/shared/api/errors';
import { useToast } from '@/shared/hooks/useToast';
import { useRecordingSettings } from '@/features/calls/Recording';

/** How long recordings are kept, as an administrator chooses it; 'forever' keeps them until somebody deletes them. */
const KEEP = [
  { value: '30', label: '30 days' },
  { value: '90', label: '90 days' },
  { value: '180', label: '180 days' },
  { value: '365', label: '1 year' },
  { value: 'forever', label: 'Keep forever' },
] as const;

const keepValue = (days: number | null) => (days == null ? 'forever' : String(days));
const keepDays = (value: string) => (value === 'forever' ? null : Number(value));

/**
 * Whether calls in the organization can be recorded, and for how long
 * recordings are kept, for whoever may change the organization's settings.
 * Recording is off until an administrator turns it on here.
 */
export function CallRecordingTab() {
  const toast = useToast();
  const queryClient = useQueryClient();
  const { data: settings, isPending, error } = useRecordingSettings();
  const [saving, setSaving] = useState(false);

  const save = async (next: Pick<RecordingSettings, 'enabled' | 'retentionDays'>) => {
    setSaving(true);
    try {
      const res = await callsApi.setRecordingSettings(next);
      queryClient.setQueryData(['recording-settings'], res.data);
    } catch (err) {
      toast.error(apiErrorMessage(err, 'Could not save the recording setting.'));
    } finally {
      setSaving(false);
    }
  };

  if (isPending) return <LoaderCircle className="h-5 w-5 animate-spin text-muted-foreground" aria-label="Loading" />;
  if (error || !settings) return <p className="text-sm text-destructive">{apiErrorMessage(error, 'Could not load the recording setting.')}</p>;

  const kept = KEEP.find((k) => k.value === keepValue(settings.retentionDays))?.label ?? '90 days';

  return (
    <Card>
      <section aria-labelledby="call-recording-title">
        <CardHeader>
          <CardTitle id="call-recording-title" className="flex items-center gap-2">
            <Video className="h-5 w-5" aria-hidden="true" />
            Call recording
          </CardTitle>
          <p className="text-sm text-muted-foreground">
            People who may record calls (owners, admins and managers, unless you change it on Roles) get a Start recording
            button in a call. Everybody in a call is told when it is recorded, guests included, and anybody who would rather
            not be recorded can leave. Recordings are kept for {kept === 'Keep forever' ? 'as long as nobody deletes them' : kept},
            then deleted.
          </p>
        </CardHeader>
        <CardContent className="max-w-xl space-y-6">
          <div className="flex items-start justify-between gap-4 rounded-lg border border-border p-4">
            <div>
              <Label htmlFor="record-calls" className="text-base">
                Record calls
              </Label>
              <p className="mt-1 text-sm text-muted-foreground">
                {settings.enabled ? 'On. Calls can be recorded.' : 'Off. Nobody can record a call.'}
                {!settings.available && ' This server cannot record yet; ask whoever runs it to turn the recorder on.'}
              </p>
            </div>
            <Switch
              id="record-calls"
              checked={settings.enabled}
              disabled={saving || !settings.mayChange}
              onCheckedChange={(on) => void save({ enabled: on, retentionDays: settings.retentionDays })}
            />
          </div>

          <div className="space-y-2">
            <Label htmlFor="keep-recordings">Keep recordings for</Label>
            <Select
              value={keepValue(settings.retentionDays)}
              disabled={saving || !settings.mayChange}
              onValueChange={(value) => void save({ enabled: settings.enabled, retentionDays: keepDays(value) })}
            >
              <SelectTrigger id="keep-recordings" className="w-full sm:w-56">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {KEEP.map((k) => (
                  <SelectItem key={k.value} value={k.value}>
                    {k.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <p className="text-sm text-muted-foreground">
              Counted from when a recording ends. A shorter time never deletes anything sooner than a week from now, so a
              change can be undone.
            </p>
          </div>
        </CardContent>
      </section>
    </Card>
  );
}
