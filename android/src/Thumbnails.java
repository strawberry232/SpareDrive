package io.sparedrive.app;

import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.media.ThumbnailUtils;
import android.util.Size;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.OutputStream;

import mobile.Thumbnailer;

final class Thumbnails implements Thumbnailer {
    private static final int SIZE = 192;

    @Override public boolean generate(String source, String destination, boolean video) {
        Bitmap image = null;
        try {
            image = video ? ThumbnailUtils.createVideoThumbnail(new File(source), new Size(SIZE, SIZE), null)
                : loadImage(source);
            if (image == null) return false;
            try (OutputStream stream = new FileOutputStream(destination)) {
                return image.compress(Bitmap.CompressFormat.WEBP, 76, stream);
            }
        } catch (IOException | RuntimeException error) {
            return false;
        } finally {
            if (image != null) image.recycle();
        }
    }

    private static Bitmap loadImage(String file) {
        BitmapFactory.Options options = new BitmapFactory.Options();
        options.inJustDecodeBounds = true;
        BitmapFactory.decodeFile(file, options);
        if (options.outWidth <= 0 || options.outHeight <= 0) return null;
        options.inSampleSize = 1;
        while (Math.max(options.outWidth, options.outHeight) / options.inSampleSize > SIZE * 2) {
            options.inSampleSize *= 2;
        }
        options.inJustDecodeBounds = false;
        Bitmap raw = BitmapFactory.decodeFile(file, options);
        if (raw == null) return null;
        int max = Math.max(raw.getWidth(), raw.getHeight());
        if (max <= SIZE) return raw;
        Bitmap scaled = Bitmap.createScaledBitmap(raw, Math.max(1, raw.getWidth() * SIZE / max),
            Math.max(1, raw.getHeight() * SIZE / max), true);
        if (scaled != raw) raw.recycle();
        return scaled;
    }
}
