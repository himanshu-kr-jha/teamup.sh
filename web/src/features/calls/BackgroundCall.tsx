// In the TeamUp phone app, a call keeps going when you switch apps, go home or
// lock the screen, as a phone call does (nativeCall.ts). Your camera pauses
// meanwhile and comes back with you; the sound carries on both ways.

import { useEffect, useRef } from 'react';
import { useNavigate } from 'react-router-dom';
import { useLocalParticipant } from '@livekit/components-react';
import { onNativeCall, startNativeCall, stopNativeCall } from './nativeCall';

/**
 * Holds the app's call service for as long as this is on screen, which is as
 * long as the call. Render it only where hasNativeCall() is true. Renders nothing.
 */
export function BackgroundCall({ callId, title, onHangUp }: { callId: string; title: string; onHangUp: () => void }) {
  const navigate = useNavigate();
  const { localParticipant, isCameraEnabled } = useLocalParticipant();

  // The notification says the call's name, and Android is told when the camera is on.
  useEffect(() => startNativeCall(title, isCameraEnabled), [title, isCameraEnabled]);
  useEffect(() => () => stopNativeCall(), []);

  // Hanging up from the notification is the call's own Leave button.
  const hangUp = useRef(onHangUp);
  useEffect(() => {
    hangUp.current = onHangUp;
  }, [onHangUp]);
  useEffect(() => onNativeCall('hangUp', () => hangUp.current()), []);
  // Tapping it opens the call itself, wherever in the app you had gone.
  useEffect(() => onNativeCall('open', () => navigate(`/calls/${callId}`)), [callId, navigate]);

  // Out of sight, your camera pauses rather than filming your pocket, and is
  // turned back on when you come back, if it was on when you left.
  const paused = useRef(false);
  useEffect(() => {
    const onVisibility = () => {
      if (document.visibilityState === 'hidden') {
        if (!localParticipant.isCameraEnabled) return;
        paused.current = true;
        void localParticipant.setCameraEnabled(false).catch(() => {});
      } else if (paused.current) {
        paused.current = false;
        void localParticipant.setCameraEnabled(true).catch(() => {});
      }
    };
    document.addEventListener('visibilitychange', onVisibility);
    return () => document.removeEventListener('visibilitychange', onVisibility);
  }, [localParticipant]);

  return null;
}
