package sh.teamup.app;

import android.Manifest;
import android.content.Intent;
import android.os.Build;
import android.webkit.WebView;
import androidx.core.content.ContextCompat;
import com.getcapacitor.JSObject;
import com.getcapacitor.PermissionState;
import com.getcapacitor.Plugin;
import com.getcapacitor.PluginCall;
import com.getcapacitor.PluginMethod;
import com.getcapacitor.annotation.CapacitorPlugin;
import com.getcapacitor.annotation.Permission;
import com.getcapacitor.annotation.PermissionCallback;

/**
 * How the web app keeps a call going in the background (CallService). The page
 * calls start() when a call begins and whenever its name or camera changes, and
 * stop() when it ends; it hears "hangUp" when the notification's button is
 * pressed and "open" when the notification is tapped.
 *
 * In the page this is window.Capacitor's "TeamUpCall" (web/src/features/calls/nativeCall.ts).
 */
@CapacitorPlugin(
    name = "TeamUpCall",
    permissions = { @Permission(alias = "notifications", strings = { Manifest.permission.POST_NOTIFICATIONS }) }
)
public class CallServicePlugin extends Plugin {

    @Override
    public void load() {
        CallService.hangUpListener = () -> notifyListeners("hangUp", new JSObject());
    }

    @Override
    protected void handleOnDestroy() {
        CallService.hangUpListener = null;
        stopService();
    }

    @Override
    protected void handleOnNewIntent(Intent intent) {
        if (intent != null && CallService.ACTION_OPEN.equals(intent.getAction())) {
            notifyListeners("open", new JSObject());
        }
    }

    @PluginMethod
    public void start(PluginCall call) {
        // Android 13 and later show the notification only once allowed to; the
        // service runs either way, so the answer does not hold the call up.
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU && getPermissionState("notifications") != PermissionState.GRANTED) {
            requestPermissionForAlias("notifications", call, "notificationsAnswered");
            return;
        }
        startService(call);
    }

    @PermissionCallback
    private void notificationsAnswered(PluginCall call) {
        startService(call);
    }

    @PluginMethod
    public void stop(PluginCall call) {
        stopService();
        call.resolve();
    }

    private void startService(PluginCall call) {
        Intent intent = new Intent(getContext(), CallService.class)
            .setAction(CallService.ACTION_START)
            .putExtra(CallService.EXTRA_TITLE, call.getString("title", ""))
            .putExtra(CallService.EXTRA_CAMERA, Boolean.TRUE.equals(call.getBoolean("camera", false)));
        try {
            ContextCompat.startForegroundService(getContext(), intent);
        } catch (RuntimeException e) {
            // Android 12+ refuses to start one from the background.
            call.reject("The call could not be kept running in the background.", e);
            return;
        }
        keepPageAwake(true);
        call.resolve();
    }

    private void stopService() {
        keepPageAwake(false);
        if (CallService.isRunning()) {
            getContext().stopService(new Intent(getContext(), CallService.class));
        }
    }

    /**
     * The page runs in a renderer process of its own, which Android treats as
     * unimportant once the page is out of sight, and may slow or kill. During a
     * call it stays as important as the app.
     */
    private void keepPageAwake(boolean inCall) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O || getBridge() == null) return;
        getBridge().executeOnMainThread(() -> {
            WebView webView = getBridge().getWebView();
            if (webView != null) webView.setRendererPriorityPolicy(WebView.RENDERER_PRIORITY_IMPORTANT, !inCall);
        });
    }
}
