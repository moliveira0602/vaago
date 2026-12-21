-- Preserve the occupied interval of each service even when its catalog buffers change.
ALTER TABLE booking_services
  ADD COLUMN IF NOT EXISTS buffer_before_minutes_snapshot INTEGER NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS buffer_after_minutes_snapshot INTEGER NOT NULL DEFAULT 0;

-- Historical values are unavailable for older rows; use the current catalog as a best-effort backfill.
UPDATE booking_services AS bs
SET buffer_before_minutes_snapshot = s.buffer_before_minutes,
    buffer_after_minutes_snapshot = s.buffer_after_minutes
FROM services AS s
WHERE s.tenant_id = bs.tenant_id AND s.id = bs.service_id;

ALTER TABLE booking_services
  ADD CONSTRAINT booking_services_buffer_before_nonnegative CHECK (buffer_before_minutes_snapshot >= 0),
  ADD CONSTRAINT booking_services_buffer_after_nonnegative CHECK (buffer_after_minutes_snapshot >= 0);
