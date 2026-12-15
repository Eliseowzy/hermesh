#pragma once
#include <stddef.h>
#include <stdint.h>
char *hermesh_office_preview(const uint8_t *source, size_t length, const uint8_t *request, size_t size);
void hermesh_office_free(char *result);
