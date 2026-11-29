<?php

use App\Database\PostgresMigration;

return new class extends PostgresMigration
{
    public function up(): void
    {
        $this->sql('gtfs_studio_failure_history.up');
    }

    public function down(): void
    {
        $this->sql('gtfs_studio_failure_history.down');
    }
};
