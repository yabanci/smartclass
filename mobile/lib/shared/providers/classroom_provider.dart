import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/api/endpoints/classroom_endpoints.dart';
import '../../core/cache/offline_cache.dart';
import '../models/classroom.dart';
import 'auth_provider.dart';

final classroomEndpointsProvider = Provider<ClassroomEndpoints>(
  (ref) => ClassroomEndpoints(ref.watch(apiClientProvider)),
);

/// `true` when the list currently displayed was loaded from cache.
class ClassroomFromCacheNotifier extends Notifier<bool> {
  @override
  bool build() => false;

  void set(bool value) => state = value;
}

final classroomFromCacheProvider =
    NotifierProvider<ClassroomFromCacheNotifier, bool>(
  ClassroomFromCacheNotifier.new,
);

class ClassroomListNotifier extends Notifier<AsyncValue<List<Classroom>>> {
  late final ClassroomEndpoints _endpoints;

  @override
  AsyncValue<List<Classroom>> build() {
    _endpoints = ref.read(classroomEndpointsProvider);
    Future.microtask(load);
    return const AsyncValue.loading();
  }

  Future<void> load() async {
    state = const AsyncValue.loading();
    try {
      final list = await _endpoints.list();
      // Persist fresh data to cache
      await OfflineCache.instance.put(
        OfflineCache.boxClassrooms,
        'all',
        list.map((c) => c.toJson()).toList(),
      );
      ref.read(classroomFromCacheProvider.notifier).set(false);
      state = AsyncValue.data(list);
    } catch (e, st) {
      // Fall back to cache on any error
      final entry = OfflineCache.instance.get<List<Classroom>>(
        OfflineCache.boxClassrooms,
        'all',
        parser: (raw) => (raw as List<dynamic>)
            .map((e) => Classroom.fromJson(e as Map<String, dynamic>))
            .toList(),
      );
      if (entry != null) {
        ref.read(classroomFromCacheProvider.notifier).set(true);
        state = AsyncValue.data(entry.data);
      } else {
        ref.read(classroomFromCacheProvider.notifier).set(false);
        state = AsyncValue.error(e, st);
      }
    }
  }

  // Throws on error — callers must handle
  Future<Classroom> create(String name, {String? description}) async {
    final classroom =
        await _endpoints.create(name: name, description: description);
    await load();
    return classroom;
  }

  Future<void> delete(String id) async {
    await _endpoints.delete(id);
    await load();
  }
}

final classroomListProvider =
    NotifierProvider<ClassroomListNotifier, AsyncValue<List<Classroom>>>(
  ClassroomListNotifier.new,
);

class ActiveClassroomNotifier extends Notifier<Classroom?> {
  @override
  Classroom? build() => null;

  void select(Classroom classroom) => state = classroom;
  void clear() => state = null;
}

final activeClassroomProvider =
    NotifierProvider<ActiveClassroomNotifier, Classroom?>(
  ActiveClassroomNotifier.new,
);
