import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/api/endpoints/device_endpoints.dart';
import '../../core/cache/offline_cache.dart';
import '../models/device.dart';
import 'auth_provider.dart';

final deviceEndpointsProvider = Provider<DeviceEndpoints>(
  (ref) => DeviceEndpoints(ref.watch(apiClientProvider)),
);

/// `true` when the device list currently displayed was loaded from cache.
/// Keyed by classroomId.
class DeviceFromCacheNotifier extends Notifier<bool> {
  @override
  bool build() => false;

  void set(bool value) => state = value;
}

final deviceFromCacheProvider =
    NotifierProvider.family<DeviceFromCacheNotifier, bool, String>(
  (_) => DeviceFromCacheNotifier(),
);

class DeviceListNotifier extends Notifier<AsyncValue<List<Device>>> {
  final String classroomId;
  late final DeviceEndpoints _endpoints;

  DeviceListNotifier(this.classroomId);

  String get _cacheKey => 'devices:$classroomId';

  @override
  AsyncValue<List<Device>> build() {
    _endpoints = ref.read(deviceEndpointsProvider);
    Future.microtask(load);
    return const AsyncValue.loading();
  }

  Future<void> load() async {
    state = const AsyncValue.loading();
    try {
      final list = await _endpoints.listByClassroom(classroomId);
      await OfflineCache.instance.put(
        OfflineCache.boxDevices,
        _cacheKey,
        list.map((d) => d.toJson()).toList(),
      );
      ref.read(deviceFromCacheProvider(classroomId).notifier).set(false);
      state = AsyncValue.data(list);
    } catch (e, st) {
      final entry = OfflineCache.instance.get<List<Device>>(
        OfflineCache.boxDevices,
        _cacheKey,
        parser: (raw) => (raw as List<dynamic>)
            .map((e) => Device.fromJson(e as Map<String, dynamic>))
            .toList(),
      );
      if (entry != null) {
        ref.read(deviceFromCacheProvider(classroomId).notifier).set(true);
        state = AsyncValue.data(entry.data);
      } else {
        ref.read(deviceFromCacheProvider(classroomId).notifier).set(false);
        state = AsyncValue.error(e, st);
      }
    }
  }

  Future<void> sendCommand(String deviceId, String type,
      {dynamic value}) async {
    final updated = await _endpoints.sendCommand(deviceId, type, value: value);
    // B-106: update optimistic state first, then reload unconditionally
    state.whenData((devices) {
      state = AsyncValue.data([
        for (final d in devices)
          if (d.id == deviceId) updated else d
      ]);
    });
    await load();
  }

  Future<Device> create({
    required String name,
    required String type,
    required String brand,
    required String driver,
    Map<String, dynamic>? config,
  }) async {
    final device = await _endpoints.create(
      classroomId: classroomId,
      name: name,
      type: type,
      brand: brand,
      driver: driver,
      config: config,
    );
    await load();
    return device;
  }

  Future<void> delete(String id) async {
    await _endpoints.delete(id);
    // B-107: await load() so callers know when the list is refreshed
    await load();
  }

  void updateDevice(Device updated) {
    state.whenData((devices) {
      final idx = devices.indexWhere((d) => d.id == updated.id);
      if (idx >= 0) {
        final newList = [...devices];
        newList[idx] = updated;
        state = AsyncValue.data(newList);
      } else {
        state = AsyncValue.data([...devices, updated]);
      }
    });
  }
}

final deviceListProvider = NotifierProvider.family<DeviceListNotifier,
    AsyncValue<List<Device>>, String>(
  (classroomId) => DeviceListNotifier(classroomId),
);
