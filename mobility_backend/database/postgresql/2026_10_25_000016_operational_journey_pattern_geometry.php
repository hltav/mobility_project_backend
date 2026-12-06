<?php

use App\Database\PostgresMigration;

return new class extends PostgresMigration
{
    public function up(): void
    {
        $this->sql('operational_journey_pattern_geometry.up');
    }

    public function down(): void
    {
        $this->sql('operational_journey_pattern_geometry.down');
    }
};
