import 'dart:async';

import 'package:connectivity_plus/connectivity_plus.dart';
import 'package:flutter/material.dart';

import '../../app.dart';
import '../../core/connection/connection_mode.dart';
import '../../core/connection/resolver.dart';
import '../../core/i18n/app_localizations.dart';

class OfflineBanner extends StatefulWidget {
  final Widget child;
  const OfflineBanner({super.key, required this.child});

  @override
  State<OfflineBanner> createState() => _OfflineBannerState();
}

class _OfflineBannerState extends State<OfflineBanner>
    with WidgetsBindingObserver {
  bool _offline = false;
  // C-016: separate flag for when network is up but server is unreachable.
  bool _unreachable = false;
  late StreamSubscription<List<ConnectivityResult>> _sub;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _sub = Connectivity().onConnectivityChanged.listen((results) {
      final isOffline = results.every((r) => r == ConnectivityResult.none);
      if (!mounted) return;
      if (isOffline) {
        // No connectivity at all.
        setState(() {
          _offline = true;
          _unreachable = false;
        });
      } else {
        // Network is up — resolve server reachability.
        _checkReachability();
      }
    });
    // Initial check on first mount — covers the case where the app starts
    // while connectivity_plus is reporting steady state (no change event
    // will arrive), but the backend was unreachable at app launch.
    _checkReachability();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    // Re-resolve when the app comes back to the foreground. Without this
    // the banner is sticky after a transient backend hiccup (e.g. a deploy
    // restart): the user puts the phone down, the backend comes back, but
    // the offline_banner only listens to connectivity_plus events which
    // do not fire when the underlying network state is steady. The user
    // would have to swipe-close + reopen the app to recover.
    if (state == AppLifecycleState.resumed) {
      _checkReachability();
    }
  }

  Future<void> _checkReachability() async {
    final state = await ConnectionResolver.instance.resolve();
    if (!mounted) return;
    setState(() {
      _offline = false;
      _unreachable = state.mode == ConnectionMode.unreachable;
    });
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    _sub.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final l = AppLocalizations.of(context);
    final showBanner = _offline || _unreachable;
    final message = _offline
        ? l.offlineNoInternet
        // C-016: distinct message when server is unreachable.
        : l.offlineUnreachable;

    return Column(
      children: [
        AnimatedContainer(
          duration: const Duration(milliseconds: 300),
          height: showBanner ? 32 : 0,
          color: kDanger,
          child: showBanner
              ? Center(
                  child: Text(
                    message,
                    style: const TextStyle(color: Colors.white, fontSize: 12),
                  ),
                )
              : null,
        ),
        Expanded(child: widget.child),
      ],
    );
  }
}
