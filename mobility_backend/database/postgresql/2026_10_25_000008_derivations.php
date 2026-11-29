<?php

use App\Database\PostgresMigration;

return new class extends PostgresMigration
{
    public function up(): void
    {
        $this->sql('derivations.up');
    }

    public function down(): void
    {
        $this->sql('derivations.down');
    }
};
