import 'dart:async';

import 'package:connectivity_plus/connectivity_plus.dart';
import 'package:flutter/material.dart';

import '../../app.dart';
import '../../core/connection/connection_mode.dart';
import '../../core/connection/resolver.dart';
import '../../core/i18n/app_localizations.dart';
import '../../core/ws/ws_client.dart';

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
  // Real-time updates lost — WS gave up after max reconnect attempts. REST
  // still works, but the device list won't update on its own; we surface a
  // softer yellow banner so the user knows pull-to-refresh is needed.
  bool _wsFailed = false;

  late StreamSubscription<List<ConnectivityResult>> _connSub;
  late StreamSubscription<WsState> _wsSub;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addObserver(this);
    _connSub = Connectivity().onConnectivityChanged.listen((results) {
      final isOffline = results.every((r) => r == ConnectivityResult.none);
      if (!mounted) return;
      if (isOffline) {
        setState(() {
          _offline = true;
          _unreachable = false;
        });
      } else {
        _checkReachability();
      }
    });
    _wsSub = WsClient.instance.connectionState.listen((s) {
      if (!mounted) return;
      setState(() {
        _wsFailed = s == WsState.failed;
      });
    });
    _checkReachability();
  }

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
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
    _connSub.cancel();
    _wsSub.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final l = AppLocalizations.of(context);

    // Connectivity/reachability errors trump the WS-failed banner — if the
    // network is down or the API isn't reachable the user already sees red,
    // a second softer banner would just be noise.
    final showHardBanner = _offline || _unreachable;
    final showSoftBanner = !showHardBanner && _wsFailed;

    final message = _offline
        ? l.offlineNoInternet
        : _unreachable
            ? l.offlineUnreachable
            : l.offlineRealtimeLost;

    final color = showHardBanner ? kDanger : const Color(0xFFD97706); // amber-600

    return Column(
      children: [
        AnimatedContainer(
          duration: const Duration(milliseconds: 300),
          height: (showHardBanner || showSoftBanner) ? 32 : 0,
          color: color,
          child: (showHardBanner || showSoftBanner)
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
