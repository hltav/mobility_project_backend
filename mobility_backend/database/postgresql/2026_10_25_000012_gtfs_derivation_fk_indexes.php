<?php

use App\Database\PostgresMigration;

return new class extends PostgresMigration
{
    public function up(): void
    {
        $this->sql('gtfs_derivation_fk_indexes.up');
    }

    public function down(): void
    {
        $this->sql('gtfs_derivation_fk_indexes.down');
    }
};
