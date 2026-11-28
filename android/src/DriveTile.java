package io.sparedrive.app;

import android.app.PendingIntent;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.os.Build;
import android.service.quicksettings.Tile;
import android.service.quicksettings.TileService;

public final class DriveTile extends TileService {
    static void invalidate(Context context) {
        requestListeningState(context, new ComponentName(context, DriveTile.class));
    }

    @Override public void onStartListening() {
        Tile tile = getQsTile();
        if (tile == null) return;
        tile.setState(DriveService.state.running || DriveService.state.starting ? Tile.STATE_ACTIVE : Tile.STATE_INACTIVE);
        tile.setSubtitle(DriveService.state.draining ? "停机中" : DriveService.state.running ? "运行中" : "已关闭");
        tile.updateTile();
    }

    @Override public void onClick() {
        if (DriveService.state.running || DriveService.state.starting) {
            DriveService.request(this, DriveService.DRAIN);
        } else if (Build.VERSION.SDK_INT >= 34) {
            Intent open = new Intent(this, MainActivity.class).putExtra("start", true)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
            startActivityAndCollapse(PendingIntent.getActivity(this, 8, open, PendingIntent.FLAG_IMMUTABLE));
        } else {
            DriveService.request(this, DriveService.START);
        }
    }
}
