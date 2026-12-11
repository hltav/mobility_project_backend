
# Backend Dockerfile for Mobility Project
# Builds the Laravel API and serves it with php artisan serve.

# Isolated CLI target: no web server, importers or automatic migrations.
FROM php:8.3-cli AS postgres-tools
RUN apt-get update && apt-get install -y --no-install-recommends libpq-dev libonig-dev libxml2-dev \
    && docker-php-ext-install pdo_pgsql mbstring dom xml xmlwriter \
    && rm -rf /var/lib/apt/lists/*
WORKDIR /workspace

FROM php:8.3-fpm AS php-dependencies

# Install PhpRedis in the final PHP runtime, preserving the existing extensions.
RUN apt-get update && apt-get install -y \
    git \
    curl \
    zip \
    unzip \
    libzip-dev \
    libonig-dev \
    libxml2-dev \
    libicu-dev \
    libpq-dev \
    && docker-php-ext-install pdo_mysql pdo_pgsql mbstring exif pcntl bcmath zip intl \
    && pecl install redis-6.1.0 \
    && docker-php-ext-enable redis \
    && rm -rf /var/lib/apt/lists/*

COPY --from=composer:latest /usr/bin/composer /usr/bin/composer

WORKDIR /var/www/html

COPY mobility_backend/composer.json mobility_backend/composer.lock ./

RUN composer install \
    --prefer-dist \
    --no-progress \
    --no-interaction \
    --no-scripts

FROM node:20-alpine AS node-builder

WORKDIR /var/www/html

# Atualiza o npm dentro da imagem de build
RUN npm install -g npm@10.9.4

COPY mobility_backend/package.json mobility_backend/package-lock.json mobility_backend/vite.config.js ./
COPY mobility_backend/resources/ ./resources/

# Instala as dependências do frontend Laravel
# Requer package-lock.json válido
RUN npm ci --no-audit --no-fund

# Tailwind scans the pagination views shipped by Laravel.
COPY --from=php-dependencies /var/www/html/vendor/laravel/framework/src/Illuminate/Pagination/resources/views/ ./vendor/laravel/framework/src/Illuminate/Pagination/resources/views/

RUN npm run build

FROM php-dependencies AS runtime

COPY mobility_backend/entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh

COPY mobility_backend/app/ ./app/
COPY mobility_backend/bootstrap/ ./bootstrap/
COPY mobility_backend/config/ ./config/
COPY mobility_backend/database/ ./database/
COPY mobility_backend/public/ ./public/
COPY mobility_backend/resources/ ./resources/
COPY mobility_backend/routes/ ./routes/
COPY mobility_backend/artisan ./

# Local runtime data/cache are excluded from the context; retain Laravel's dirs.
RUN mkdir -p bootstrap/cache storage/app/private storage/app/public \
    storage/framework/cache/data storage/framework/sessions \
    storage/framework/views storage/logs

COPY --from=node-builder /var/www/html/public/build ./public/build

RUN composer dump-autoload --optimize

EXPOSE 8000

ENTRYPOINT ["/entrypoint.sh"]
