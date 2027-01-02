import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { Video } from 'lucide-react';
import { Button, IconButton } from '@teamup/ui/button';
import { CreateCallDialog } from '@/features/calls/CreateCallDialog';
import type { RingState } from '@/features/calls/CallViewPage';

/**
 * Start a call now: the quieter of the page's two ways to meet. Words on a
 * computer, the camera icon alone on a phone, where the header has no room.
 */
export function CallNow() {
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant="outline" className="hidden sm:inline-flex" onClick={() => setOpen(true)}>
        <Video aria-hidden="true" />
        Call now
      </Button>
      <IconButton label="Call now" variant="secondary" className="rounded-full sm:hidden" onClick={() => setOpen(true)}>
        <Video aria-hidden="true" />
      </IconButton>
      <CreateCallDialog
        open={open}
        onOpenChange={setOpen}
        // Starting a call rings whoever is on it, so its caller goes straight in to hear it ring.
        onCreated={(id) => navigate(`/calls/${id}`, { state: { ring: 'placed' } satisfies RingState })}
      />
    </>
  );
}
