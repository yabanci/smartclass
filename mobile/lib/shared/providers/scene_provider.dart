import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/api/endpoints/scene_endpoints.dart';
import '../../core/cache/offline_cache.dart';
import '../models/scene.dart';
import 'auth_provider.dart';

final sceneEndpointsProvider = Provider<SceneEndpoints>(
  (ref) => SceneEndpoints(ref.watch(apiClientProvider)),
);

/// `true` when the scene list currently displayed was loaded from cache.
/// Keyed by classroomId.
class SceneFromCacheNotifier extends Notifier<bool> {
  @override
  bool build() => false;

  void set(bool value) => state = value;
}

final sceneFromCacheProvider =
    NotifierProvider.family<SceneFromCacheNotifier, bool, String>(
  (_) => SceneFromCacheNotifier(),
);

class SceneListNotifier extends Notifier<AsyncValue<List<Scene>>> {
  final String classroomId;
  late final SceneEndpoints _endpoints;

  SceneListNotifier(this.classroomId);

  String get _cacheKey => 'scenes:$classroomId';

  @override
  AsyncValue<List<Scene>> build() {
    _endpoints = ref.read(sceneEndpointsProvider);
    Future.microtask(load);
    return const AsyncValue.loading();
  }

  Future<void> load() async {
    state = const AsyncValue.loading();
    try {
      final list = await _endpoints.listByClassroom(classroomId);
      await OfflineCache.instance.put(
        OfflineCache.boxScenes,
        _cacheKey,
        list.map((s) => s.toJson()).toList(),
      );
      ref.read(sceneFromCacheProvider(classroomId).notifier).set(false);
      state = AsyncValue.data(list);
    } catch (e, st) {
      final entry = OfflineCache.instance.get<List<Scene>>(
        OfflineCache.boxScenes,
        _cacheKey,
        parser: (raw) => (raw as List<dynamic>)
            .map((e) => Scene.fromJson(e as Map<String, dynamic>))
            .toList(),
      );
      if (entry != null) {
        ref.read(sceneFromCacheProvider(classroomId).notifier).set(true);
        state = AsyncValue.data(entry.data);
      } else {
        ref.read(sceneFromCacheProvider(classroomId).notifier).set(false);
        state = AsyncValue.error(e, st);
      }
    }
  }

  // Throws on error — caller shows message to user
  Future<SceneRunResult> run(String sceneId) => _endpoints.run(sceneId);

  Future<void> create({
    required String name,
    String? description,
    required List<SceneStep> steps,
  }) async {
    await _endpoints.create(
      classroomId: classroomId,
      name: name,
      description: description,
      steps: steps,
    );
    await load();
  }

  Future<void> delete(String id) async {
    await _endpoints.delete(id);
    await load();
  }
}

final sceneListProvider =
    NotifierProvider.family<SceneListNotifier, AsyncValue<List<Scene>>, String>(
  (classroomId) => SceneListNotifier(classroomId),
);
