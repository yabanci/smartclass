import 'package:dio/dio.dart';

import '../../config/app_config.dart';
import 'connection_mode.dart';

class ConnectionResolver {
  ConnectionResolver._();

  static final ConnectionResolver instance = ConnectionResolver._();

  ConnectionState? _current;

  ConnectionState get current =>
      _current ??
      ConnectionState(
        mode: ConnectionMode.remote,
        baseUrl: appConfig.apiBaseUrl,
      );

  Future<ConnectionState> resolve() async {
    final remoteBase = appConfig.apiBaseUrl;
    final remoteRoot = remoteBase.endsWith('/api/v1')
        ? remoteBase.substring(0, remoteBase.length - '/api/v1'.length)
        : remoteBase;
    final remoteReachable = await _ping(remoteRoot);

    _current = ConnectionState(
      mode: remoteReachable ? ConnectionMode.remote : ConnectionMode.unreachable,
      baseUrl: remoteBase,
    );
    return _current!;
  }

  Future<bool> _ping(String baseUrl) async {
    try {
      final dio = Dio(BaseOptions(
        connectTimeout: const Duration(seconds: 5),
        receiveTimeout: const Duration(seconds: 5),
      ));
      // B-206: only 2xx counts as reachable; 404 is not a healthy endpoint.
      final response = await dio.get('$baseUrl/healthz');
      return response.statusCode != null &&
          response.statusCode! >= 200 &&
          response.statusCode! < 300;
    } catch (_) {
      return false;
    }
  }

  // B-109: use Uri.parse to safely convert http→ws and preserve the /api/v1 path.
  // B-302: keep path intact so callers can append /ws directly.
  String get wsBaseUrl {
    final uri = Uri.parse(current.baseUrl);
    final wsScheme = uri.scheme == 'https' ? 'wss' : 'ws';
    return uri.replace(scheme: wsScheme).toString();
  }
}
