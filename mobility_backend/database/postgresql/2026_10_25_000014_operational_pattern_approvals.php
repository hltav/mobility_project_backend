<?php

use App\Database\PostgresMigration;

return new class extends PostgresMigration
{
    public function up(): void
    {
        $this->sql('operational_pattern_approvals.up');
    }

    public function down(): void
    {
        $this->sql('operational_pattern_approvals.down');
    }
};
