// C-016: unreachable signals network up but server is not responding.
enum ConnectionMode { remote, unreachable }

class ConnectionState {
  final ConnectionMode mode;
  final String baseUrl;

  const ConnectionState({required this.mode, required this.baseUrl});

  bool get isUnreachable => mode == ConnectionMode.unreachable;
}
