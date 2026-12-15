# iOS Simulator sandboxes

An iOS service assigns a fresh simulator to a Karibako sandbox. Xcode and the simulator run on a Mac worker. The sandbox sends a source archive to the worker for `xcodebuild` and receives the logs and results. The worker can run on the same Mac as Karibako or on a remote Mac reached over SSH. When you use a remote worker, install Xcode on the worker Mac. The grant selects the worker, runtime, and device type. Each job gets its own source, DerivedData, and test results directories.

## Set up the Mac

Install Xcode and the desired iOS Simulator runtime on the Mac. Select that Xcode with `xcode-select` or set `DEVELOPER_DIR` in the worker's environment. Complete Xcode's first-launch setup before use. Run these commands as the account that will run the worker to find the identifiers for the grant.

```sh
xcodebuild -version
xcrun simctl list runtimes
xcrun simctl list devicetypes
```

For a remote worker, install the same Karibako version on the Mac in a directory on the SSH account's noninteractive PATH. Configure a host alias on the Karibako host using OpenSSH, add the Mac's verified host key to known_hosts, and provision key authentication for an account that can use Xcode and Simulator.

```sshconfig
Host karibako-build-mac
    HostName mac.example.net
    User karibako-worker
    IdentityFile ~/.ssh/karibako-worker
    IdentitiesOnly yes
```

Grant only trusted checkouts. Uploaded projects can execute build phases and package plugins with the worker account's permissions. The simulator assignment and private job directories isolate ordinary device and build state. Use a dedicated, credential-free Mac worker or an externally isolated macOS environment for code you cannot trust.

## Grant a simulator to a checkout

Put the following request in the project's `karibako.toml`.

```toml
[[services]]
name = "ios"
kind = "ios-simulator"
port = 9580
runtime = "com.apple.CoreSimulator.SimRuntime.iOS-18-5"
device_type = "com.apple.CoreSimulator.SimDeviceType.iPhone-16"
```

In `$KARIBAKO_HOME/config.toml`, put an exact match for the checkout. Omit `ssh_host` when Karibako and Xcode run on the same Mac. For Windows or Linux Karibako hosts, set it to the OpenSSH alias.

```toml
[[grants]]
repo = "/absolute/path/to/checkout"
name = "ios"
kind = "ios-simulator"
port = 9580
runtime = "com.apple.CoreSimulator.SimRuntime.iOS-18-5"
device_type = "com.apple.CoreSimulator.SimDeviceType.iPhone-16"
ssh_host = "karibako-build-mac"
```

On Windows use a single-quoted literal for the checkout path, for example `repo = 'C:\src\app'`. The worker connection and SSH credentials stay on the host. Run `karibako plan --repo .` to check the grant and `karibako create ios-test --repo .` to provision a device.

To skip initial device setup on each sandbox, create a clean simulator on the worker, boot it once, and shut it down. Set `simulator_template` in the host grant to its UUID. The template must match the runtime and device type. Karibako creates and deletes a separate clone for each sandbox. Keep the template free of app data and credentials because its contents become the clone's starting state.

## Build, test and export

Inside a Linux guest, obtain the assigned device ID and send the Swift package or Xcode project to the worker.

```sh
cd /workspace
wget -qO- http://127.0.0.1:9580/device

# Include the paths that the scheme actually needs.
tar -czf /tmp/source.tar.gz Package.swift Sources Tests
base64 /tmp/source.tar.gz > /tmp/source.base64
wget -T 1200 -O /tmp/ios-results.tar.gz --post-file=/tmp/source.base64 \
    --header='Content-Type: application/base64' \
    http://127.0.0.1:9580/test/MyScheme
mkdir -p /artifacts/ios
tar -xzf /tmp/ios-results.tar.gz -C /artifacts/ios
cat /artifacts/ios/xcodebuild.log
test "$(cat /artifacts/ios/xcodebuild.status)" -eq 0
```

For an Xcode project or workspace, send the relative path in the `X-Karibako-Project` header, for example `--header='X-Karibako-Project: App.xcworkspace'`, and use a shared scheme. Use `POST /build/MyScheme` for a build without tests. Percent-encode spaces in scheme names. The worker sets the destination, disables code signing and parallel simulator cloning, and gives each Xcode invocation up to 16 minutes. Automatic package version resolution is disabled. Include dependency pins and make the pinned dependencies available to the Mac worker.

The base64 wrapper lets the guest's BusyBox `wget` send the archive as text. A binary-safe client can send the gzip archive directly with `Content-Type: application/gzip`.

The first test boots the device automatically. To prepare the assigned device in advance, send an empty `POST /boot`. It returns the device ID once the simulator is ready.

The response includes the Xcode exit status and log even when compilation or tests fail. When Xcode writes a result bundle, the worker preserves its internal filenames in `tests.xcresult.zip`. Unzip it before opening `tests.xcresult` in Xcode. The worker collects simulator boot logs and a screenshot before testing. When the device is still available after testing, it refreshes the screenshot and collects a unified log and any available crash reports. Xcode may include additional crash diagnostics in the result bundle. Inspect `karibako logs ios-test` if a device or diagnostic command fails. Archives accept regular files and directories, up to 10,000 entries and 256 MiB.

Run `karibako export ios-test --artifacts` on the host. The usual Karibako export and destroy guards apply. `karibako stop` shuts down and deletes the simulator, and `karibako start` rechecks the grant and provisions a fresh device. `karibako destroy` retries pending simulator cleanup before removing its local state. Export artifacts before destroying the sandbox.

## Integration test

The [iOS Simulator lifecycle workflow](../.github/workflows/ios.yml) uses Xcode and hardware-accelerated QEMU on a GitHub-hosted Intel Mac. It starts two real Karibako Linux guests and runs XCTest in each, one sandbox at a time, because concurrent guest boots and Xcode builds starve the hosted runner. Each simulator is shut down after its test and the harness waits for the host load to drop before it creates each sandbox and before each build. Every guest command has its own timeout, and the whole run stops after 40 minutes, printing the host and guest processes, guest console and supervisor logs. One uses a local worker and one connects to a worker over a pinned SSH connection on the runner. The test verifies distinct simulator state and exported artifacts and checks that destroying one sandbox leaves the other device intact.

To run the same harness on an Intel Mac with HVF, QEMU, Xcode 16.4 and iOS 18.5 installed:

```sh
sh scripts/build-macos.sh --arch amd64
python3 scripts/test-ios.py build/darwin-amd64/karibako /tmp/karibako-ios-results
```

The workflow runs automatically on pull requests that change the iOS worker, VM integration, or simulator test harness. Shared Karibako changes use the regular platform checks. Dispatch the iOS workflow manually when a shared change, workflow edit, or release candidate needs an end-to-end Simulator check.
