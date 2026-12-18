#pragma once
#include <stdint.h>

enum { AMG_OK, AMG_SLOW, AMG_INDEFINITE, AMG_BROKEN, AMG_STOPPED, AMG_FAILED };

#ifdef __cplusplus
extern "C" {
#endif
/* The symmetric matrix by the entries of its upper triangle, column by column. NULL on error. */
void *amg_new(int64_t n, const int64_t *start, const int32_t *rows, const double *v, const int32_t *place,
              int64_t nodes, const double *xyz, int threads, char *err, int errsize);
/* Overwrites b with the solution when it gives AMG_OK; leaves it otherwise. */
int amg_solve(void *handle, double *b, double tol, int maxiter, const int32_t *stop, int *iterations, double *residual,
              char *err, int errsize);
/* The memory that a system keeps, in bytes. */
int64_t amg_bytes(void *handle);
void amg_free(void *handle);
#ifdef __cplusplus
}
#endif
