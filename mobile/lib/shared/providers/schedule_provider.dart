import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/api/endpoints/schedule_endpoints.dart';
import '../../core/cache/offline_cache.dart';
import '../models/lesson.dart';
import 'auth_provider.dart';

final scheduleEndpointsProvider = Provider<ScheduleEndpoints>(
  (ref) => ScheduleEndpoints(ref.watch(apiClientProvider)),
);

/// `true` when the week schedule displayed was loaded from cache.
/// Keyed by classroomId.
class ScheduleFromCacheNotifier extends Notifier<bool> {
  @override
  bool build() => false;

  void set(bool value) => state = value;
}

final scheduleFromCacheProvider =
    NotifierProvider.family<ScheduleFromCacheNotifier, bool, String>(
  (_) => ScheduleFromCacheNotifier(),
);

class ScheduleNotifier extends Notifier<AsyncValue<Map<String, List<Lesson>>>> {
  final String classroomId;
  late final ScheduleEndpoints _endpoints;

  ScheduleNotifier(this.classroomId);

  String get _cacheKey => 'schedule:$classroomId';

  @override
  AsyncValue<Map<String, List<Lesson>>> build() {
    _endpoints = ref.read(scheduleEndpointsProvider);
    Future.microtask(load);
    return const AsyncValue.loading();
  }

  Future<void> load() async {
    state = const AsyncValue.loading();
    try {
      final week = await _endpoints.getWeek(classroomId);
      // Persist: serialise Map<String, List<Lesson>> as Map<String, List<Map>>
      final serialised = week.map(
        (day, lessons) =>
            MapEntry(day, lessons.map((l) => l.toJson()).toList()),
      );
      await OfflineCache.instance.put(
        OfflineCache.boxSchedules,
        _cacheKey,
        serialised,
      );
      ref.read(scheduleFromCacheProvider(classroomId).notifier).set(false);
      state = AsyncValue.data(week);
    } catch (e, st) {
      final entry = OfflineCache.instance.get<Map<String, List<Lesson>>>(
        OfflineCache.boxSchedules,
        _cacheKey,
        parser: (raw) {
          final map = raw as Map<String, dynamic>;
          return map.map(
            (day, lessons) => MapEntry(
              day,
              (lessons as List<dynamic>)
                  .map((l) => Lesson.fromJson(l as Map<String, dynamic>))
                  .toList(),
            ),
          );
        },
      );
      if (entry != null) {
        ref.read(scheduleFromCacheProvider(classroomId).notifier).set(true);
        state = AsyncValue.data(entry.data);
      } else {
        ref.read(scheduleFromCacheProvider(classroomId).notifier).set(false);
        state = AsyncValue.error(e, st);
      }
    }
  }

  Future<void> addLesson({
    required String subject,
    required int dayOfWeek,
    required String startsAt,
    required String endsAt,
    String? notes,
  }) async {
    await _endpoints.create(
      classroomId: classroomId,
      subject: subject,
      dayOfWeek: dayOfWeek,
      startsAt: startsAt,
      endsAt: endsAt,
      notes: notes,
    );
    await load();
  }

  Future<void> deleteLesson(String id) async {
    await _endpoints.delete(id);
    await load();
  }
}

final scheduleProvider = NotifierProvider.family<ScheduleNotifier,
    AsyncValue<Map<String, List<Lesson>>>, String>(
  (classroomId) => ScheduleNotifier(classroomId),
);

final currentLessonProvider =
    FutureProvider.family<Lesson?, String>((ref, classroomId) {
  final endpoints = ref.watch(scheduleEndpointsProvider);
  return endpoints.getCurrent(classroomId);
});
