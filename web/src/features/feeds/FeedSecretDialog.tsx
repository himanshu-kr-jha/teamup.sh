import { useState } from 'react';
import { Check, Copy } from 'lucide-react';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/shared/components/ui/dialog';
import { Button } from '@/shared/components/ui/button';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/shared/components/ui/tabs';
import { useToast } from '@/shared/hooks/useToast';
import {
  curlSnippet,
  gitlabSteps,
  harborSteps,
  notifyDownload,
  notifySnippet,
  tektonSnippet,
  type SnippetInput,
} from './snippets';
import type { FeedSource, FeedVerifyMode } from './types';

/** What to show once: the address and, when verification asks for one, the secret. */
export interface Reveal {
  feedName: string;
  url?: string;
  secret?: string;
  verify: { mode: FeedVerifyMode; header: string };
  /** A GitLab feed's dialog gives GitLab's steps; anything else, the webhook's. */
  source?: FeedSource;
}

function CopyButton({ text, label }: { text: string; label: string }) {
  const toast = useToast();
  const [copied, setCopied] = useState(false);
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      className="shrink-0"
      aria-label={label}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
          setCopied(true);
          setTimeout(() => setCopied(false), 1500);
        } catch {
          toast.error('Could not copy. Select it and copy it instead.');
        }
      }}
    >
      {copied ? <Check className="mr-1.5 h-3.5 w-3.5 text-emerald-600" aria-hidden="true" /> : <Copy className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />}
      {copied ? 'Copied' : 'Copy'}
    </Button>
  );
}

function Value({ label, value }: { label: string; value: string }) {
  return (
    <div className="space-y-1">
      <p className="text-xs font-medium text-muted-foreground">{label}</p>
      <div className="flex items-center gap-2">
        <code
          data-testid="feed-secret-value"
          className="min-w-0 flex-1 select-all break-all rounded-md border border-border bg-muted px-2.5 py-2 font-mono text-xs"
        >
          {value}
        </code>
        <CopyButton text={value} label={`Copy ${label.toLowerCase()}`} />
      </div>
    </div>
  );
}

function Snippet({ text }: { text: string }) {
  return (
    <div className="space-y-1.5">
      <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all rounded-md border border-border bg-muted p-2.5 font-mono text-xs">{text}</pre>
      <CopyButton text={text} label="Copy this command" />
    </div>
  );
}

/**
 * The feed's address and secret, shown the one time they are known. The server
 * keeps only a hash of each, so closing this loses them: say so, plainly.
 */
export function FeedSecretDialog({ reveal, onClose }: { reveal: Reveal | null; onClose: () => void }) {
  const baseUrl = typeof window === 'undefined' ? '' : window.location.origin;
  const input: SnippetInput | null =
    reveal?.url ? { url: reveal.url, verify: reveal.verify, secret: reveal.secret, baseUrl } : null;
  const gitlab = reveal?.source === 'gitlab';
  const secretLabel = gitlab
    ? 'Secret token'
    : reveal?.verify.mode === 'hmac'
      ? 'Signing key'
      : `Value for the ${reveal?.verify.header || 'Authorization'} header`;

  return (
    <Dialog open={!!reveal} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle>{reveal?.url ? `${reveal.feedName} is ready` : `New secret for ${reveal?.feedName ?? 'the feed'}`}</DialogTitle>
          <DialogDescription>
            Copy {reveal?.url && reveal.secret ? 'these' : 'this'} now. It will not be shown again.
            {reveal?.url ? ' If you lose the address, replace it from the feed and use the new one.' : ' If you lose it, change the verification again to make another.'}
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-3">
          {reveal?.url && <Value label="Address" value={reveal.url} />}
          {reveal?.secret && <Value label={secretLabel} value={reveal.secret} />}
        </div>

        {input && gitlab && (
          <div className="space-y-1.5">
            <p className="text-xs font-medium text-muted-foreground">In GitLab</p>
            <ol className="list-decimal space-y-1 pl-5 text-xs text-muted-foreground" data-testid="feed-gitlab-steps">
              {gitlabSteps(input).map((step) => (
                <li key={step} className="break-all">{step}</li>
              ))}
            </ol>
          </div>
        )}

        {input && !gitlab && (
          <Tabs defaultValue="notify">
            <TabsList className="w-full">
              <TabsTrigger value="notify" className="flex-1">teamup-notify</TabsTrigger>
              <TabsTrigger value="tekton" className="flex-1">Tekton</TabsTrigger>
              <TabsTrigger value="harbor" className="flex-1">Harbor</TabsTrigger>
              <TabsTrigger value="curl" className="flex-1">curl</TabsTrigger>
            </TabsList>
            <TabsContent value="notify" className="space-y-2">
              <p className="text-xs text-muted-foreground">
                For deploy scripts and servers. Get the script from <code className="font-mono">{notifyDownload(baseUrl)}</code>.
              </p>
              <Snippet text={notifySnippet(input)} />
            </TabsContent>
            <TabsContent value="tekton" className="space-y-2">
              <p className="text-xs text-muted-foreground">Point Tekton's events at this feed.</p>
              <Snippet text={tektonSnippet(input)} />
            </TabsContent>
            <TabsContent value="harbor" className="space-y-2">
              <ol className="list-decimal space-y-1 pl-5 text-xs text-muted-foreground">
                {harborSteps(input).map((step) => (
                  <li key={step} className="break-all">{step}</li>
                ))}
              </ol>
            </TabsContent>
            <TabsContent value="curl" className="space-y-2">
              <p className="text-xs text-muted-foreground">Anything that can send a web request works.</p>
              <Snippet text={curlSnippet(input)} />
            </TabsContent>
          </Tabs>
        )}

        <DialogFooter>
          <Button onClick={onClose}>I have copied it</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
