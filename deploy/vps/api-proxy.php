<?php
// Proxy mínimo para a API Go (127.0.0.1:8480). Existe porque a conta não pode configurar o
// ProxyPass do Apache (ver deploy/vps/README.md). Só encaminha /api/v1/*, o manifest e as páginas
// públicas das barbearias (/b/<slug>, logótipo e QR), o sitemap.xml e o robots.txt do domínio principal,
// e (só leitura) o preçário e o estado do registo que a home mostra.
declare(strict_types=1);

const UPSTREAM = 'http://127.0.0.1:8480';
const MAX_BODY = 1048576; // 1 MB (o logo tem no máximo 150 KB)

function fail(int $code, string $msg): never {
    http_response_code($code);
    header('Content-Type: application/json');
    echo json_encode(['error' => $msg]);
    exit;
}

$uri = $_SERVER['REQUEST_URI'] ?? '';
$path = parse_url($uri, PHP_URL_PATH) ?: '';
$query = parse_url($uri, PHP_URL_QUERY);
if ($path === '/manifest.webmanifest') {
    $path = '/api/v1/public/manifest.webmanifest';
}
// Páginas públicas (HTML para pessoas e motores de pesquisa): só no domínio principal e só leitura.
$page = (bool) preg_match('#^/(b/[a-z0-9-]{1,63}(/logo|/qr\.png)?|sitemap\.xml|robots\.txt)$#', $path);
// Preçário e estado do registo: só leitura, mas também em app.vaago.online (o formulário de registo vive lá).
$readonly = (bool) preg_match('#^/api/v1/public/(plans|signup/status)$#', $path);
$public = $page || $readonly;
if (!$public && (strpos($path, '/api/v1/') !== 0 || strpos($path, '..') !== false || !preg_match('#^/api/v1/[A-Za-z0-9._~%/\-]*$#', $path))) {
    fail(404, 'não encontrado');
}
// Só o nosso domínio; este valor é o que a API usa para escolher a barbearia.
$host = strtolower(explode(':', $_SERVER['HTTP_HOST'] ?? '')[0]);
if (!preg_match('/^([a-z0-9-]+\.)*vaago\.online$/', $host)) {
    fail(400, 'domínio inválido');
}
$method = $_SERVER['REQUEST_METHOD'] ?? 'GET';
if (!in_array($method, ['GET', 'HEAD', 'POST', 'PUT', 'PATCH', 'DELETE'], true)) {
    fail(405, 'método não permitido');
}
if ($public && !in_array($method, ['GET', 'HEAD'], true)) {
    fail(405, 'método não permitido');
}
if ($page && !preg_match('/^(www\.)?vaago\.online$/', $host)) {
    fail(404, 'não encontrado');
}
$body = null;
if (in_array($method, ['POST', 'PUT', 'PATCH', 'DELETE'], true)) {
    $body = (string) file_get_contents('php://input', false, null, 0, MAX_BODY + 1);
    if (strlen($body) > MAX_BODY) {
        fail(413, 'pedido demasiado grande');
    }
}

// Cabeçalhos construídos de raiz: o cliente nunca consegue forjar X-Forwarded-*.
$headers = ['X-Forwarded-Host: ' . $host, 'X-Forwarded-For: ' . ($_SERVER['REMOTE_ADDR'] ?? '')];
$pass = ['CONTENT_TYPE' => 'Content-Type', 'HTTP_COOKIE' => 'Cookie', 'HTTP_AUTHORIZATION' => 'Authorization',
    'HTTP_X_TENANT_ID' => 'X-Tenant-ID', 'HTTP_ACCEPT' => 'Accept', 'HTTP_USER_AGENT' => 'User-Agent'];
foreach ($pass as $server => $name) {
    if (!empty($_SERVER[$server])) {
        $headers[] = $name . ': ' . str_replace(["\r", "\n"], '', (string) $_SERVER[$server]);
    }
}

$sse = substr($path, -strlen('/business/events')) === '/business/events';
if ($sse) {
    // Fluxo contínuo: sem buffers e com duração limitada (o browser volta a ligar sozinho).
    while (ob_get_level() > 0) { ob_end_clean(); }
    ini_set('zlib.output_compression', '0');
    set_time_limit(0);
    header('X-Accel-Buffering: no');
}

$ch = curl_init(UPSTREAM . $path . ($query !== null && $query !== '' ? '?' . $query : ''));
curl_setopt_array($ch, [
    CURLOPT_CUSTOMREQUEST => $method,
    CURLOPT_HTTPHEADER => $headers,
    CURLOPT_CONNECTTIMEOUT => 3,
    CURLOPT_TIMEOUT => $sse ? 55 : 30,
    CURLOPT_FOLLOWLOCATION => false,
    CURLOPT_NOBODY => $method === 'HEAD',
    CURLOPT_HEADERFUNCTION => function ($ch, string $line): int {
        $len = strlen($line);
        $trim = trim($line);
        if (stripos($trim, 'HTTP/') === 0) {
            $parts = explode(' ', $trim, 3);
            if (isset($parts[1])) { http_response_code((int) $parts[1]); }
        } elseif (preg_match('/^(Content-Type|Cache-Control|Set-Cookie|ETag|Content-Disposition|Content-Security-Policy|X-Robots-Tag|Content-Language|Last-Modified|Vary|Link):/i', $trim)) {
            header($trim, stripos($trim, 'Set-Cookie:') !== 0);
        }
        return $len;
    },
    CURLOPT_WRITEFUNCTION => function ($ch, string $data): int {
        echo $data;
        flush();
        return strlen($data);
    },
]);
if ($body !== null) {
    curl_setopt($ch, CURLOPT_POSTFIELDS, $body);
}
if (!curl_exec($ch) && curl_errno($ch) !== CURLE_OPERATION_TIMEDOUT) {
    if (!headers_sent()) { fail(502, 'API indisponível'); }
}
curl_close($ch);
