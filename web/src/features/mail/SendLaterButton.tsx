import { useState } from 'react';
import { ChevronDown, Clock } from 'lucide-react';
import { Button } from '@teamup/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@teamup/ui/dialog';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '@teamup/ui/dropdown-menu';
import { Field } from '@teamup/ui/field';
import { Input } from '@teamup/ui/input';
import { cn } from '@/shared/utils/cn';
import { customTimeProblem, laterPresets, parseLocal, scheduledWords } from './sendLater';
import { format } from 'date-fns';

/**
 * The half of the Send button that sends later (MailCompose board): a menu of
 * times, and Pick a time for any other.
 */
export function SendLaterButton({ disabled, onPick, className }: { disabled?: boolean; onPick: (at: Date) => void; className?: string }) {
  const [now, setNow] = useState(() => new Date());
  const [picking, setPicking] = useState(false);
  const [value, setValue] = useState('');
  const [tried, setTried] = useState(false);
  const problem = customTimeProblem(value, new Date());

  return (
    <>
      <DropdownMenu onOpenChange={(open) => open && setNow(new Date())}>
        <DropdownMenuTrigger asChild>
          <Button type="button" aria-label="Send later" title="Send later" disabled={disabled} className={cn('shrink-0 gap-0.5 px-2', className)}>
            <Clock aria-hidden="true" />
            <ChevronDown className="size-3 opacity-80" aria-hidden="true" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-64">
          <DropdownMenuLabel>Send later</DropdownMenuLabel>
          {laterPresets(now).map((p) => (
            <DropdownMenuItem key={p.label} onSelect={() => onPick(p.at)} className="justify-between gap-3">
              <span>{p.label}</span>
              <span className="text-caption text-muted-foreground">{scheduledWords(p.at, now).replace(/^(today|tomorrow) at /, '')}</span>
            </DropdownMenuItem>
          ))}
          <DropdownMenuSeparator />
          <DropdownMenuItem
            onSelect={() => {
              setValue(format(new Date(Date.now() + 86_400_000), "yyyy-MM-dd'T'09:00"));
              setTried(false);
              setPicking(true);
            }}
          >
            Pick a time...
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      <Dialog open={picking} onOpenChange={setPicking}>
        <DialogContent className="sm:max-w-sm">
          <DialogHeader>
            <DialogTitle>Send later</DialogTitle>
            <DialogDescription>The message waits in Scheduled and goes by itself at this time.</DialogDescription>
          </DialogHeader>
          <form
            id="send-later-form"
            onSubmit={(e) => {
              e.preventDefault();
              setTried(true);
              const at = parseLocal(value);
              if (problem || !at) return;
              setPicking(false);
              onPick(at);
            }}
          >
            <Field label="Day and time" error={tried ? (problem ?? undefined) : undefined}>
              <Input type="datetime-local" value={value} onChange={(e) => setValue(e.target.value)} />
            </Field>
          </form>
          <DialogFooter>
            <Button variant="outline" onClick={() => setPicking(false)}>
              Cancel
            </Button>
            <Button type="submit" form="send-later-form">
              Schedule
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
