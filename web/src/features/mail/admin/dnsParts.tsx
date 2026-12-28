import { CircleCheck, CircleDashed, CircleX, Copy, TriangleExclamationPoint } from 'lucide-react';
import { Button } from '@/shared/components/ui/button';
import { useToast } from '@/shared/hooks/useToast';
import { cn, formatRelativeTime } from '@/shared/utils/cn';
import { checkedAtKnown, dnsValues, isLongValue, recordLabel, stateWords, toneOf, type DnsCheck, type Tone } from './checks';

// The pieces every DNS record on Organization, Mail is shown with: a check's
// row, what was found, and a value with its Copy button.

const TONE_ICON: Record<Tone, typeof CircleCheck> = {
  green: CircleCheck,
  red: CircleX,
  amber: TriangleExclamationPoint,
  grey: CircleDashed,
};

const TONE_CLASS: Record<Tone, string> = {
  green: 'text-emerald-600 dark:text-emerald-400',
  red: 'text-destructive',
  amber: 'text-amber-600 dark:text-amber-400',
  grey: 'text-muted-foreground',
};

/**
 * One record's check: its name and state, then what TeamUp expected, what it
 * found and how to fix it, stacked (never a table, so it fits a phone).
 */
export function CheckRow({ check, recordShown }: { check: DnsCheck; recordShown?: boolean }) {
  const tone = toneOf(check);
  const Icon = TONE_ICON[tone];
  const label = recordLabel(check.record);
  // Where the record to publish is already shown above the row, the row says only what was found and what to do.
  const values = recordShown ? [] : dnsValues(check.expected);
  const showDetail = check.state !== 'ok' || check.record === 'dkim' || check.record === 'spf' || check.record === 'dmarc';
  return (
    <div
      data-testid="mail-check"
      data-record={check.record}
      data-state={check.state}
      className={cn('min-w-0 space-y-2 rounded-md border p-3', tone === 'grey' ? 'border-dashed bg-muted/40' : 'border-border')}
    >
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
        <Icon className={cn('h-4 w-4 shrink-0', TONE_CLASS[tone])} aria-hidden="true" />
        <span className="font-medium">{label}</span>
        {tone !== 'grey' && <span className={cn('text-sm', TONE_CLASS[tone])}>{stateWords(check)}</span>}
        {checkedAtKnown(check.checkedAt) && check.state !== 'not-yet' && (
          <span className="ml-auto text-xs text-muted-foreground">Checked {formatRelativeTime(check.checkedAt)}</span>
        )}
      </div>
      {check.state === 'not-yet' ? (
        <p className="text-sm text-muted-foreground">{check.fix}</p>
      ) : (
        showDetail && (
          <div className="space-y-2">
            {values.map((v, i) =>
              v.type ? (
                <div key={i} className="space-y-1">
                  <p className="text-xs text-muted-foreground">
                    Expected {v.type} record <span className="break-all font-mono">{v.name}</span>
                  </p>
                  <DnsValueBox label={label} kind="value" index={values.length > 1 ? i + 1 : undefined} value={v.value} />
                </div>
              ) : (
                <p key={i} className="text-sm text-muted-foreground">
                  {v.value}
                </p>
              )
            )}
            {check.state !== 'ok' && <FoundLine check={check} />}
            {check.state !== 'ok' && check.fix && (
              <p className="text-sm">
                <span className="font-medium">How to fix: </span>
                {check.fix}
              </p>
            )}
            {check.note && <p className="text-sm text-amber-700 dark:text-amber-300">{check.note}</p>}
          </div>
        )
      )}
    </div>
  );
}

export function FoundLine({ check }: { check: DnsCheck }) {
  return (
    <div className="space-y-1">
      <p className="text-xs text-muted-foreground">Found</p>
      <p className="whitespace-pre-wrap break-all rounded bg-muted px-2 py-1 font-mono text-xs">{check.found || 'Nothing'}</p>
    </div>
  );
}

/**
 * A DNS name or value with its Copy button. A long value (a DKIM key) wraps
 * inside its monospace box and is never cut off.
 */
export function DnsValueBox({ label, kind, value, index }: { label: string; kind: 'name' | 'value'; value: string; index?: number }) {
  const toast = useToast();
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      toast.success('Copied.');
    } catch {
      toast.error('Could not copy. Select the text and copy it yourself.');
    }
  };
  const name = `Copy ${label} ${kind}${index ? ` ${index}` : ''}`;
  return (
    <div className="flex min-w-0 items-start gap-2">
      <code
        data-testid={kind === 'value' ? 'dns-value' : 'dns-name'}
        className={cn(
          'min-w-0 flex-1 rounded-md border border-border bg-muted px-2 py-[5px] font-mono text-xs leading-5',
          isLongValue(value) ? 'whitespace-pre-wrap break-all' : 'break-all'
        )}
      >
        {value}
      </code>
      <Button type="button" size="icon" variant="outline" className="h-8 w-8 shrink-0" aria-label={name} title={name} onClick={() => void copy()}>
        <Copy className="h-4 w-4" aria-hidden="true" />
      </Button>
    </div>
  );
}
