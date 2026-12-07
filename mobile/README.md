# ASG Mobile

Flutter mobile client for ASG (Android & iOS). Connects to **ASG Desktop** running on your computer over your local network so models stay on your computer while chats, streaming replies, tool calls, and permission gates sync live in both directions.

## Connecting to your computer

1. In **ASG Desktop**, open **Settings → Phone access** and turn on **Allow paired phones to connect**. It is off by default; while it is off nothing on your network can reach ASG. The bridge listens on port `7789` (change it with `ASG_MOBILE_ADDR`, e.g. `0.0.0.0:7790`; `ASG_MOBILE_ADDR=off` keeps it off even if the setting is on).
2. Make sure your phone and computer are on the same Wi-Fi network.
3. Open **ASG Mobile** — it scans your network automatically and also lets you type your computer's IP address (e.g. `192.168.1.42` or `192.168.1.42:7789`).
4. The first time, the phone asks for a pairing code. On the computer choose **Pair a phone** and type the 6-digit code it shows. A code works once, for two minutes, and is cancelled after five wrong tries.

### Security

- Every API call and the event stream need the device token the phone got when it paired (`Authorization: Bearer …`). The computer stores only a SHA-256 hash of each token, in `mobile-devices.json` in the ASG config folder.
- **Unpair** a phone in **Settings → Phone access** to revoke its token at once; its open connection is dropped.
- Requests from web browsers (anything with an `Origin` or `Sec-Fetch-*` header) are refused, and no CORS headers are sent, so a web page can't drive ASG on `localhost` or your LAN.
- A phone can approve a tool for its session only. "Always allow everywhere" must be chosen on the computer. Settings, config, quitting and phone-access controls are never reachable over the network.
- Traffic is plain HTTP on your local network. Use it on networks you trust.

## In-app updates (Android, no Play Store)

Open **Settings → App Updates (GitHub)** to check `kxngHADES/asg-harness` for the latest release, download `asg-mobile_android.apk`, and launch Android's in-place installer without uninstalling.

For GitHub Actions releases to upgrade in place cleanly every time, Android requires every APK to be signed with the same keystore. Generate one once and add 4 repository secrets in GitHub:

```sh
keytool -genkey -v -keystore asg-release.jks -keyalg RSA -keysize 2048 -validity 10000 -alias asg
base64 -w 0 asg-release.jks   # paste into ANDROID_KEYSTORE_BASE64
```

Secrets: `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS` (`asg`), `ANDROID_KEY_PASSWORD`.

## Development

```sh
cd mobile
flutter pub get
flutter analyze
flutter test
flutter run
```

## App icon

The launcher icons for Android (legacy + adaptive) and iOS (`AppIcon.appiconset`) as well as `assets/icon/appicon.png` are generated from `../desktop/build/appicon.png`.
