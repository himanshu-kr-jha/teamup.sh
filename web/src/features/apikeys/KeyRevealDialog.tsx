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
import { claudeCodeSnippet, curlSnippet, cursorSnippet, genericSnippet, mcpUrl } from './keys';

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

function Snippet({ text, testId }: { text: string; testId: string }) {
  return (
    <div className="space-y-1.5">
      <pre data-testid={testId} className="max-h-48 overflow-auto whitespace-pre-wrap break-all rounded-md border border-border bg-muted p-2.5 font-mono text-xs">
        {text}
      </pre>
      <CopyButton text={text} label="Copy this" />
    </div>
  );
}

export interface Reveal {
  name: string;
  secret: string;
}

/**
 * The new key, the one time it is known, and how to connect an agent with it.
 * The server keeps only a hash, so closing this loses it: say so, plainly.
 */
export function KeyRevealDialog({ reveal: asked, onClose }: { reveal: Reveal | null; onClose: () => void }) {
  const origin = typeof window === 'undefined' ? '' : window.location.origin;
  // The last key shown stays in the dialog while it fades out, rather than the
  // dialog emptying as it goes.
  const [kept, setKept] = useState<Reveal | null>(asked);
  if (asked && asked !== kept) setKept(asked);
  const reveal = asked ?? kept;
  const input = reveal ? { origin, secret: reveal.secret } : null;
  return (
    <Dialog open={!!asked} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-xl">
        <DialogHeader>
          <DialogTitle className="break-anywhere">{reveal ? `${reveal.name} is ready` : 'Your new key'}</DialogTitle>
          <DialogDescription>
            Copy the key now. It will not be shown again. If you lose it, revoke it and make another.
          </DialogDescription>
        </DialogHeader>

        {reveal && input && (
          <>
            <div className="space-y-1">
              <p className="text-xs font-medium text-muted-foreground">API key</p>
              <div className="flex items-center gap-2">
                <code
                  data-testid="api-key-secret"
                  className="min-w-0 flex-1 select-all break-all rounded-md border border-border bg-muted px-2.5 py-2 font-mono text-xs"
                >
                  {reveal.secret}
                </code>
                <CopyButton text={reveal.secret} label="Copy the API key" />
              </div>
            </div>

            <Tabs defaultValue="claude">
              <TabsList className="w-full">
                <TabsTrigger value="claude" className="flex-1">Claude Code</TabsTrigger>
                <TabsTrigger value="cursor" className="flex-1">Cursor</TabsTrigger>
                <TabsTrigger value="other" className="flex-1">Other</TabsTrigger>
                <TabsTrigger value="curl" className="flex-1">curl</TabsTrigger>
              </TabsList>
              <TabsContent value="claude" className="space-y-2">
                <p className="text-xs text-muted-foreground">
                  Run this once in a terminal. Add <code className="font-mono">--scope user</code> to have TeamUp in every project.
                </p>
                <Snippet text={claudeCodeSnippet(input)} testId="api-key-snippet-claude" />
              </TabsContent>
              <TabsContent value="cursor" className="space-y-2">
                <p className="text-xs text-muted-foreground">
                  Put this in <code className="font-mono">~/.cursor/mcp.json</code>, or merge it with what is there.
                </p>
                <Snippet text={cursorSnippet(input)} testId="api-key-snippet-cursor" />
              </TabsContent>
              <TabsContent value="other" className="space-y-2">
                <p className="text-xs text-muted-foreground">
                  Any MCP client that speaks Streamable HTTP: the address is <code className="break-all font-mono">{mcpUrl(origin)}</code> and the key goes in the Authorization header.
                </p>
                <Snippet text={genericSnippet(input)} testId="api-key-snippet-other" />
              </TabsContent>
              <TabsContent value="curl" className="space-y-2">
                <p className="text-xs text-muted-foreground">The same tasks over the REST API, for scripts.</p>
                <Snippet text={curlSnippet(input)} testId="api-key-snippet-curl" />
              </TabsContent>
            </Tabs>
          </>
        )}

        <DialogFooter>
          <Button onClick={onClose}>I have copied it</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
