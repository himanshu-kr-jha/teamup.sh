package sh.teamup.app;

import android.Manifest;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.content.pm.ServiceInfo;
import android.media.AudioAttributes;
import android.media.AudioFocusRequest;
import android.media.AudioManager;
import android.os.Build;
import android.os.IBinder;
import android.os.PowerManager;
import androidx.core.app.NotificationCompat;
import androidx.core.app.ServiceCompat;
import androidx.core.content.ContextCompat;

/**
 * Keeps a call going while the app is out of sight: switched away from, sent
 * home or behind a locked screen. Android stops or starves an app nobody is
 * looking at, microphone included, unless it runs a foreground service with a
 * notification saying so; this is that service, for as long as the call lasts.
 *
 * The web app starts and stops it (CallServicePlugin). The notification brings
 * the call back when tapped, and its Hang up button leaves the call.
 */
public class CallService extends Service {

    /** Starts the service, or updates its notification and what it holds. */
    static final String ACTION_START = "sh.teamup.app.call.START";
    /** The notification's Hang up button. */
    static final String ACTION_HANG_UP = "sh.teamup.app.call.HANG_UP";
    /** The notification itself, tapped: MainActivity is opened with this. */
    static final String ACTION_OPEN = "sh.teamup.app.call.OPEN";

    static final String EXTRA_TITLE = "title";
    static final String EXTRA_CAMERA = "camera";

    private static final String CHANNEL = "call";
    private static final int NOTIFICATION_ID = 1001;
    // Long enough for any call; only a guard against a lock left held by mistake.
    private static final long WAKE_LOCK_MS = 8L * 60 * 60 * 1000;

    /** Told when somebody hangs up from the notification. */
    interface HangUpListener {
        void onHangUp();
    }

    static volatile HangUpListener hangUpListener;
    private static volatile boolean running;

    /** Whether a call is holding the service now. */
    static boolean isRunning() {
        return running;
    }

    private long since;
    private int types = -1;
    private PowerManager.WakeLock wakeLock;
    private AudioManager audio;
    private AudioFocusRequest focusRequest;
    private final AudioManager.OnAudioFocusChangeListener focusListener = (change) -> {
        // The call goes on whatever else wants the sound; WebRTC handles it.
    };

    @Override
    public IBinder onBind(Intent intent) {
        return null;
    }

    @Override
    public int onStartCommand(Intent intent, int flags, int startId) {
        String action = intent == null ? null : intent.getAction();
        if (ACTION_HANG_UP.equals(action)) {
            HangUpListener listener = hangUpListener;
            if (listener != null) listener.onHangUp();
            stopSelf();
            return START_NOT_STICKY;
        }
        if (!ACTION_START.equals(action)) {
            // Brought back by the system after the app was killed: the call that
            // wanted it is gone with the page, so there is nothing to keep.
            stopSelf();
            return START_NOT_STICKY;
        }

        String title = intent.getStringExtra(EXTRA_TITLE);
        boolean camera = intent.getBooleanExtra(EXTRA_CAMERA, false);
        boolean first = !running;
        if (first) since = System.currentTimeMillis();
        Notification notification = buildNotification(title);
        int wanted = typesFor(camera);

        if (first || (wanted & ~types) != 0) {
            // A new service, or one that needs more than it already holds (the
            // camera turned on): Android must be told again, which it allows
            // while the app is on screen, as it is when somebody does either.
            if (!goForeground(notification, wanted) && !goForeground(notification, playbackType())) {
                if (first) stopSelf();
                return START_NOT_STICKY;
            }
        } else {
            // Holding less than before (the camera turned off) is fine as it is:
            // only the notification's words change.
            NotificationManager manager = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
            manager.notify(NOTIFICATION_ID, notification);
        }

        if (first) {
            running = true;
            holdOn();
        }
        return START_NOT_STICKY;
    }

    @Override
    public void onTaskRemoved(Intent rootIntent) {
        // Swiped out of the recent apps: the page, and the call with it, is gone.
        stopSelf();
        super.onTaskRemoved(rootIntent);
    }

    @Override
    public void onDestroy() {
        running = false;
        letGo();
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE);
        super.onDestroy();
    }

    private boolean goForeground(Notification notification, int wanted) {
        try {
            ServiceCompat.startForeground(this, NOTIFICATION_ID, notification, wanted);
            types = wanted;
            return true;
        } catch (RuntimeException e) {
            // Not allowed now (Android 12+ from the background, or a permission
            // taken away meanwhile); the caller falls back or gives up.
            return false;
        }
    }

    /**
     * What the service says it uses, which Android 14 and later checks against
     * the permissions given: the microphone, the camera while it is on, and
     * playback for somebody who said no to both and can still listen.
     */
    private int typesFor(boolean camera) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return playbackType();
        int wanted = 0;
        if (granted(Manifest.permission.RECORD_AUDIO)) wanted |= ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE;
        if (camera && granted(Manifest.permission.CAMERA)) wanted |= ServiceInfo.FOREGROUND_SERVICE_TYPE_CAMERA;
        return wanted == 0 ? playbackType() : wanted;
    }

    private static int playbackType() {
        return Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q ? ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK : 0;
    }

    private boolean granted(String permission) {
        return ContextCompat.checkSelfPermission(this, permission) == PackageManager.PERMISSION_GRANTED;
    }

    private Notification buildNotification(String title) {
        NotificationManager manager = (NotificationManager) getSystemService(NOTIFICATION_SERVICE);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O && manager.getNotificationChannel(CHANNEL) == null) {
            NotificationChannel channel = new NotificationChannel(
                CHANNEL,
                getString(R.string.call_channel),
                NotificationManager.IMPORTANCE_LOW
            );
            channel.setDescription(getString(R.string.call_channel_description));
            channel.setShowBadge(false);
            manager.createNotificationChannel(channel);
        }

        Intent open = new Intent(this, MainActivity.class)
            .setAction(ACTION_OPEN)
            .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP | Intent.FLAG_ACTIVITY_REORDER_TO_FRONT);
        PendingIntent openCall = PendingIntent.getActivity(
            this,
            0,
            open,
            PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE
        );
        PendingIntent hangUp = PendingIntent.getService(
            this,
            1,
            new Intent(this, CallService.class).setAction(ACTION_HANG_UP),
            PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE
        );

        String name = title == null || title.trim().isEmpty() ? getString(R.string.call_default_title) : title.trim();
        return new NotificationCompat.Builder(this, CHANNEL)
            .setSmallIcon(R.drawable.ic_stat_call)
            .setContentTitle(name)
            .setContentText(getString(R.string.call_tap_to_return))
            .setContentIntent(openCall)
            .addAction(R.drawable.ic_stat_hang_up, getString(R.string.call_hang_up), hangUp)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setSilent(true)
            .setCategory(NotificationCompat.CATEGORY_CALL)
            .setPriority(NotificationCompat.PRIORITY_LOW)
            .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)
            .setWhen(since)
            .setShowWhen(true)
            .setUsesChronometer(true)
            .setForegroundServiceBehavior(NotificationCompat.FOREGROUND_SERVICE_IMMEDIATE)
            .build();
    }

    /**
     * Keeps the processor awake with the screen off, and takes the sound from
     * music and the like, as a phone call does. The audio mode (earpiece or
     * loudspeaker) is left to WebRTC, which sets it whenever the microphone is
     * on; forcing it here would move a meeting's sound to the earpiece.
     */
    private void holdOn() {
        PowerManager power = (PowerManager) getSystemService(Context.POWER_SERVICE);
        wakeLock = power.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "TeamUp:call");
        wakeLock.setReferenceCounted(false);
        wakeLock.acquire(WAKE_LOCK_MS);

        audio = (AudioManager) getSystemService(Context.AUDIO_SERVICE);
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            focusRequest = new AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN)
                .setAudioAttributes(
                    new AudioAttributes.Builder()
                        .setUsage(AudioAttributes.USAGE_VOICE_COMMUNICATION)
                        .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
                        .build()
                )
                .setOnAudioFocusChangeListener(focusListener)
                .build();
            audio.requestAudioFocus(focusRequest);
        } else {
            audio.requestAudioFocus(focusListener, AudioManager.STREAM_VOICE_CALL, AudioManager.AUDIOFOCUS_GAIN);
        }
    }

    private void letGo() {
        if (wakeLock != null && wakeLock.isHeld()) wakeLock.release();
        wakeLock = null;
        if (audio != null) {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                if (focusRequest != null) audio.abandonAudioFocusRequest(focusRequest);
            } else {
                audio.abandonAudioFocus(focusListener);
            }
        }
        audio = null;
        focusRequest = null;
        types = -1;
    }
}
