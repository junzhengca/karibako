package dev.karibako.probe;

import android.app.Activity;
import android.app.Instrumentation;
import android.os.Bundle;

public final class Probe extends Instrumentation {
    @Override public void onCreate(Bundle arguments) {
        super.onCreate(arguments);
        start();
    }

    @Override public void onStart() {
        Bundle result = new Bundle();
        result.putString("karibako", getTargetContext().getPackageName());
        finish(Activity.RESULT_OK, result);
    }
}
