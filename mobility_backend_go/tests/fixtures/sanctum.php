<?php

// Runs the locked PHP implementation against an in-memory fixture database.
require getenv('SANCTUM_PHP_VENDOR').'/autoload.php';
require __DIR__.'/../../../mobility_backend/app/Models/User.php';

use App\Models\User;
use Illuminate\Auth\AuthManager;
use Illuminate\Config\Repository;
use Illuminate\Container\Container;
use Illuminate\Database\Capsule\Manager;
use Illuminate\Events\Dispatcher;
use Illuminate\Hashing\Argon2IdHasher;
use Illuminate\Hashing\HashManager;
use Illuminate\Http\Request;
use Illuminate\Support\Carbon;
use Illuminate\Support\DateFactory;
use Illuminate\Support\Facades\Facade;
use Laravel\Sanctum\Guard;
use Laravel\Sanctum\PersonalAccessToken;

date_default_timezone_set('UTC');
$container = new Container();
Container::setInstance($container);
Facade::setFacadeApplication($container);
$container->instance('config', new Repository([
    'sanctum' => ['guard' => [], 'token_prefix' => 'fixture_'],
    'auth' => ['providers' => ['users' => ['model' => User::class]]],
    'hashing' => ['driver' => 'argon2id', 'argon' => ['memory' => 32768, 'time' => 3, 'threads' => 1]],
]));
$container->instance('date', new DateFactory());
$container->instance('hash', new HashManager($container));
$events = new Dispatcher($container);
$container->instance('events', $events);
$database = new Manager($container);
$database->addConnection(['driver' => 'sqlite', 'database' => ':memory:', 'prefix' => '']);
$database->setEventDispatcher($events);
$database->bootEloquent();
$pdo = $database->getConnection()->getPdo();
$pdo->exec('CREATE TABLE users (
    id INTEGER PRIMARY KEY, name TEXT, email TEXT, password TEXT, remember_token TEXT,
    email_verified_at TEXT, google_id TEXT, avatar TEXT, created_at TEXT, updated_at TEXT
)');
$pdo->exec('CREATE TABLE personal_access_tokens (
    id INTEGER PRIMARY KEY, tokenable_type TEXT, tokenable_id INTEGER, name TEXT, token TEXT UNIQUE,
    abilities TEXT, last_used_at TEXT, expires_at TEXT, created_at TEXT, updated_at TEXT
)');
Carbon::setTestNow(Carbon::parse('2026-12-01T12:00:00Z'));

$input = json_decode(stream_get_contents(STDIN), true, flags: JSON_THROW_ON_ERROR);
$pepper = hex2bin($input['pepper']);
$prehashed = hash_hmac('sha256', $input['password'], $pepper, true);
$argon = new Argon2IdHasher(['memory' => 32768, 'time' => 3, 'threads' => 1]);
if ($argv[1] === 'mint') {
    $user = User::create([
        'name' => 'PHP fixture',
        'email' => 'php-fixture@example.invalid',
        'password' => $argon->make($prehashed),
    ]);
    $issued = $user->createToken('api-token', ['read:fixtures']);
    $out = [
        'bearer' => $issued->plainTextToken,
        'user_id' => $user->id,
        'password_hash' => $user->getAuthPassword(),
        'row' => $issued->accessToken->getAttributes(),
    ];
} elseif ($argv[1] === 'verify') {
    $user = User::create([
        'name' => 'Go fixture',
        'email' => 'go-fixture@example.invalid',
        'password' => $input['password_hash'],
    ]);
    $row = $input['row'];
    $pdo->prepare('INSERT INTO personal_access_tokens
        (id,tokenable_type,tokenable_id,name,token,abilities,created_at,updated_at)
        VALUES (?,?,?,?,?,?,?,?)')->execute([
        $row['id'], $row['tokenable_type'], $row['tokenable_id'], $row['name'],
        $row['token'], $row['abilities'], $row['created_at'], $row['updated_at'],
    ]);
    $request = Request::create('/api/fixture', 'GET', server: ['HTTP_AUTHORIZATION' => 'Bearer '.$input['bearer']]);
    $guard = new Guard(new AuthManager($container), provider: 'users');
    $authenticated = $guard($request);
    $record = PersonalAccessToken::find($row['id']);
    $out = [
        'authenticated' => $authenticated?->id === $user->id,
        'all_abilities' => $authenticated?->tokenCan('fixture:read') === true,
        'password_valid' => $argon->check($prehashed, $user->getAuthPassword()),
        'tracked' => $record->last_used_at !== null,
    ];
} else {
    throw new InvalidArgumentException('Unknown fixture action.');
}

echo json_encode($out, JSON_THROW_ON_ERROR);
