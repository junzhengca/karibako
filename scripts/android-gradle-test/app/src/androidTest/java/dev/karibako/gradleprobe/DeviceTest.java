package dev.karibako.gradleprobe;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertTrue;

import android.os.Build;
import androidx.test.platform.app.InstrumentationRegistry;
import org.junit.Test;

public final class DeviceTest {
    @Test public void runsInsideTheAndroidApp() {
        assertTrue(Build.VERSION.SDK_INT >= 35);
        assertEquals("dev.karibako.gradleprobe",
                InstrumentationRegistry.getInstrumentation().getTargetContext().getPackageName());
    }
}
