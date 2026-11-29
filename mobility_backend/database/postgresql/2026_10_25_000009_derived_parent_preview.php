<?php

use App\Database\PostgresMigration;

return new class extends PostgresMigration
{
    public function up(): void
    {
        $this->sql('derived_parent_preview.up');
    }

    public function down(): void
    {
        $this->sql('derived_parent_preview.down');
    }
};
