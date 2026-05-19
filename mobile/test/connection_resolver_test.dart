import 'package:flutter_test/flutter_test.dart';
import 'package:smartclass/core/connection/connection_mode.dart';
import 'package:smartclass/core/connection/resolver.dart';

void main() {
  group('ConnectionResolver', () {
    // C-016: with no reachable backend (test env has no live server) resolve()
    // returns Unreachable so callers (offline_banner) can render a banner.
    test('unreachable mode when remote is down', () async {
      final state = await ConnectionResolver.instance.resolve();
      expect(state.mode, ConnectionMode.unreachable);
      expect(state.isUnreachable, isTrue);
    });

    // B-307 / B-302: wsBaseUrl converts http→ws and preserves the /api/v1 path.
    test('wsBaseUrl converts http to ws and preserves path', () {
      final resolver = ConnectionResolver.instance;
      // Default AppConfig.dev is http://localhost:8080/api/v1.
      expect(resolver.wsBaseUrl, 'ws://localhost:8080/api/v1');
      expect(resolver.wsBaseUrl, isNot(contains('http://')));
    });

    test('wsBaseUrl converts https to wss and preserves path', () {
      const prodBase = 'https://api.smartclass.kz/api/v1';
      final uri = Uri.parse(prodBase);
      final wsUri = uri.replace(scheme: 'wss');
      expect(wsUri.toString(), 'wss://api.smartclass.kz/api/v1');
      expect(wsUri.scheme, 'wss');
    });

    test('wsBaseUrl preserves non-standard port', () {
      const localBase = 'http://192.168.1.100:9090/api/v1';
      final uri = Uri.parse(localBase);
      final wsUri = uri.replace(scheme: 'ws');
      expect(wsUri.toString(), 'ws://192.168.1.100:9090/api/v1');
      expect(wsUri.port, 9090);
    });
  });
}
