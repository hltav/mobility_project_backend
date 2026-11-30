<?php

use App\Http\Controllers\AuthController;
use App\Http\Controllers\BusController;
use App\Http\Controllers\BusStopController;
use App\Http\Controllers\FavoriteController;
use App\Http\Controllers\GtfsStudioController;
use App\Http\Controllers\LineController;
use Illuminate\Support\Facades\Route;
use App\Http\Controllers\GeocodingController;

// Auth (público)
Route::prefix('auth')->group(function () {
    Route::post('/login',    [AuthController::class, 'login']);
    Route::post('/register', [AuthController::class, 'register']);
});

Route::prefix('admin')->group(function () {
    Route::post('/sync/valkey', function () {
        $processor = app(\App\Services\ProcessorService::class);
        // Dispara o sync completo no Go
        \Illuminate\Support\Facades\Http::timeout(5)
            ->post(config('services.processor.url') . '/admin/sync/valkey', []);
        return response()->json(['status' => 'started']);
    });
});

// Geocodificação
Route::post('/geocode', [GeocodingController::class, 'geocode']);
Route::get('/geocode/reverse', [GeocodingController::class, 'reverse']); // novo
Route::prefix('internal')->group(function () {
    Route::get('/lines/without-coordinates', [LineController::class, 'withoutCoordinates']);
    Route::post('/lines/update-coordinates',  [LineController::class, 'updateCoordinates']);
});

// Rotas protegidas por Sanctum
Route::middleware('auth:sanctum')->group(function () {

    Route::get('/v1/lines/{id}/vehicles/stop-progress', [\App\Http\Controllers\VehicleProgressController::class, 'index'])->whereNumber('id');
    Route::get('/v1/gtfs/preview/feeds/{feedId}/patterns/{patternId}/lines/{id}/vehicles/stop-progress',
        [\App\Http\Controllers\VehicleProgressController::class, 'preview'])->whereNumber(['feedId', 'patternId', 'id']);

    Route::get('/v1/lines/{id}/journey-patterns', [\App\Http\Controllers\JourneyPatternController::class, 'index'])->whereNumber('id');
    Route::get('/v1/gtfs/preview/feeds/{feedId}/routes/{routeId}/journey-patterns', [\App\Http\Controllers\JourneyPatternController::class, 'preview'])
        ->whereNumber(['feedId', 'routeId']);
    Route::get('/v1/gtfs/preview/feeds/{feedId}/lines/{lineId}/derived-patterns/{code}',
        [\App\Http\Controllers\JourneyPatternController::class, 'derivedPreview'])
        ->whereNumber(['feedId', 'lineId'])->where('code', '[1-9][0-9]*\.[1-9][0-9]*');
    Route::get('/v1/gtfs/preview/published/feeds/{feedId}/routes/{routeId}/journey-patterns',
        [\App\Http\Controllers\JourneyPatternController::class, 'publishedPreview'])->whereNumber(['feedId', 'routeId']);

    Route::prefix('/v1/admin/gtfs')->group(function () {
        Route::get('/routes/{code}', [GtfsStudioController::class, 'route'])->where('code', '[A-Za-z0-9][A-Za-z0-9.-]{0,31}');
        Route::post('/line-route-mappings', [GtfsStudioController::class, 'storeMapping'])->middleware('throttle:20,1');
        Route::get('/operational-mapping-approvals/{id}', [GtfsStudioController::class, 'showOperationalMappingApproval'])
            ->whereNumber('id');
        Route::post('/operational-mapping-approvals', [GtfsStudioController::class, 'approveOperationalMapping'])
            ->middleware('throttle:20,1');
        Route::post('/operational-mapping-approvals/{id}/revoke', [GtfsStudioController::class, 'revokeOperationalMapping'])
            ->whereNumber('id')->middleware('throttle:20,1');
        Route::post('/normalizations/preview', [GtfsStudioController::class, 'preview'])->middleware('throttle:20,1');
        Route::post('/normalizations', [GtfsStudioController::class, 'store'])->middleware('throttle:5,1');
        Route::get('/normalizations', [GtfsStudioController::class, 'index']);
        Route::get('/normalizations/{id}', [GtfsStudioController::class, 'show'])->whereNumber('id');
    });

    // Auth
    Route::post('/auth/logout', [AuthController::class, 'logout']);


    // Linhas — rotas estáticas SEMPRE antes das dinâmicas
    Route::get('/lines/nearby', [LineController::class, 'nearby']);
    Route::get('/lines/search', [LineController::class, 'search']);
    Route::get('/lines/{id}/stops', [LineController::class, 'stops']);
    Route::get('/lines/{lineId}/buses', [BusController::class, 'positions']);
    Route::get('/lines/{id}',   [LineController::class, 'show']);
    Route::get('/lines',        [LineController::class, 'index']);

    // Pontos de ônibus
    Route::post('/v1/stops/select', [\App\Http\Controllers\OperationalStopController::class, 'select']);
    Route::get('/stops/nearest', [BusStopController::class, 'nearest']);
    Route::get('/stops/trip-nearest', [BusStopController::class, 'tripNearest']);

    // Favoritos
    Route::get('/favorites',         [FavoriteController::class, 'index']);
    Route::post('/favorites',        [FavoriteController::class, 'store']);
    Route::delete('/favorites/{id}', [FavoriteController::class, 'destroy']);
});
