-- name: SystemPushDevices :many
SELECT * FROM push_devices WHERE user_id = $1;

-- name: DeletePushDeviceByToken :exec
DELETE FROM push_devices WHERE platform = $1 AND token = $2;
