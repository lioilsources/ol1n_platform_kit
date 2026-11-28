-- name: CopyRuianStaging :copyfrom
INSERT INTO ruian_staging (id, municipality_code, municipality, district, city_part, street, house_number,
  house_number_type, orientation_number, orientation_letter, postal_code, sjtsk_y, sjtsk_x)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13);

-- name: MergeRuianStaging :execrows
-- S-JTSK coordinates in the CSV are positive; EPSG:5514 uses negative axes.
INSERT INTO ruian_places (id, municipality_code, municipality, district, city_part, street, house_number,
  house_number_type, orientation_number, orientation_letter, postal_code, location, label, search)
SELECT s.id, s.municipality_code, s.municipality, s.district, s.city_part, s.street, s.house_number,
  s.house_number_type, s.orientation_number, s.orientation_letter, s.postal_code,
  ST_Transform(ST_SetSRID(ST_MakePoint(-s.sjtsk_y, -s.sjtsk_x), 5514), 4326)::geography,
  l.label, lower(unaccent(l.label))
FROM ruian_staging s
CROSS JOIN LATERAL (SELECT
  coalesce(s.street, coalesce(s.city_part, s.municipality)) || ' ' ||
  CASE WHEN s.house_number_type = 'ce' THEN 'č. ev. ' ELSE '' END || s.house_number::text ||
  coalesce('/' || s.orientation_number::text || coalesce(s.orientation_letter, ''), '') || ', ' ||
  substr(s.postal_code, 1, 3) || ' ' || substr(s.postal_code, 4) || ' ' || s.municipality ||
  CASE WHEN s.district IS NOT NULL AND s.district <> s.municipality THEN ' - ' || s.district
       WHEN s.city_part IS NOT NULL AND s.city_part <> s.municipality THEN ' - ' || s.city_part ELSE '' END AS label) l
ON CONFLICT (id) DO UPDATE SET municipality = EXCLUDED.municipality, district = EXCLUDED.district,
  city_part = EXCLUDED.city_part, street = EXCLUDED.street, house_number = EXCLUDED.house_number,
  house_number_type = EXCLUDED.house_number_type, orientation_number = EXCLUDED.orientation_number,
  orientation_letter = EXCLUDED.orientation_letter, postal_code = EXCLUDED.postal_code,
  location = EXCLUDED.location, label = EXCLUDED.label, search = EXCLUDED.search;

-- name: TruncateRuianStaging :exec
TRUNCATE ruian_staging;

-- name: SearchRuian :many
SELECT id, label, municipality, district, city_part, street, house_number, orientation_number,
  orientation_letter, postal_code, ST_Y(location::geometry)::float8 AS lat, ST_X(location::geometry)::float8 AS lng
FROM ruian_places
WHERE lower(unaccent(sqlc.arg(q)::text)) <% search
ORDER BY word_similarity(lower(unaccent(sqlc.arg(q)::text)), search) DESC, label
LIMIT sqlc.arg(lim);

-- name: GetRuianPlace :one
SELECT id, label, municipality, district, city_part, street, house_number, house_number_type, orientation_number,
  orientation_letter, postal_code, ST_Y(location::geometry)::float8 AS lat, ST_X(location::geometry)::float8 AS lng
FROM ruian_places WHERE id = $1;

-- name: CountRuianPlaces :one
SELECT count(*) FROM ruian_places;

-- name: CountRuianSamplePlaces :one
-- Addresses of the embedded dev sample (synthetic ids 99000000-99999999).
SELECT count(*) FROM ruian_places WHERE id BETWEEN 99000000 AND 99999999;
