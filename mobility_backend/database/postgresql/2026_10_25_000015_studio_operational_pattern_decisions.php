<?php

use App\Database\PostgresMigration;

return new class extends PostgresMigration
{
    public function up(): void
    {
        $this->sql('studio_operational_pattern_decisions.up');
    }

    public function down(): void
    {
        $this->sql('studio_operational_pattern_decisions.down');
    }
};
