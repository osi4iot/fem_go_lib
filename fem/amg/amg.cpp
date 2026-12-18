//go:build amgcl

// The conjugate gradient preconditioned by the algebraic multigrid of AMGCL (smoothed aggregation with the rigid body
// modes of the nodes, smoothed by Chebyshev), for the symmetric matrices of meshes of solids: amg.go.

#define AMGCL_NO_BOOST
#include <atomic>
#include <cmath>
#include <cstdint>
#include <cstring>
#include <exception>
#include <memory>
#include <numeric>
#include <vector>

#include <omp.h>

#include <amgcl/adapter/crs_tuple.hpp>
#include <amgcl/amg.hpp>
#include <amgcl/backend/builtin.hpp>
#include <amgcl/backend/builtin_hybrid.hpp>
#include <amgcl/coarsening/rigid_body_modes.hpp>
#include <amgcl/coarsening/smoothed_aggregation.hpp>
#include <amgcl/relaxation/chebyshev.hpp>
#include <amgcl/value_type/static_matrix.hpp>

#include "amg.h"

namespace {

typedef amgcl::static_matrix<double, 3, 3> Block;
typedef amgcl::static_matrix<float, 3, 3> BlockF;
typedef amgcl::backend::builtin_hybrid<Block, int32_t, int64_t> Matrix;
// the preconditioner in single precision: half the memory, and the iterations stay in double
typedef amgcl::backend::builtin_hybrid<BlockF, int32_t, int64_t> Coarse;
typedef amgcl::amg<Coarse, amgcl::coarsening::smoothed_aggregation, amgcl::relaxation::chebyshev> AMG;

struct System {
    int64_t n;                  // the equations given
    int64_t m;                  // those of the matrix: three a node
    std::vector<int32_t> place; // of each equation given
    std::shared_ptr<Matrix::matrix> A;
    std::unique_ptr<AMG> P;
    int threads;
};

void message(char *to, int size, const char *text) {
    std::strncpy(to, text, size - 1);
    to[size - 1] = 0;
}

double dot(const std::vector<double> &a, const std::vector<double> &b) {
    double s = 0;
    const int64_t n = a.size();
#pragma omp parallel for reduction(+ : s)
    for (int64_t i = 0; i < n; ++i) s += a[i] * b[i];
    return s;
}

} // namespace

extern "C" void *amg_new(int64_t n, const int64_t *start, const int32_t *rows, const double *v, const int32_t *place,
                         int64_t nodes, const double *xyz, int threads, char *err, int errsize) {
    try {
        omp_set_num_threads(threads);
        std::unique_ptr<System> s(new System);
        s->n = n;
        s->threads = threads;
        const int64_t m = s->m = 3 * nodes;
        s->place.assign(place, place + n);

        // both triangles, by rows, the columns ascending (place grows with the equation). A degree of freedom that a
        // support holds is an equation alone, as stiff as the others of its node.
        std::vector<int64_t> ptr(m + 1, 0);
        std::vector<double> stiff(m, 0.0);
        for (int64_t j = 0; j < n; ++j)
            for (int64_t k = start[j]; k < start[j + 1]; ++k) {
                ++ptr[place[j] + 1];
                if (rows[k] != j) ++ptr[place[rows[k]] + 1];
                else stiff[place[j]] = v[k];
            }
        for (int64_t b = 0; b < nodes; ++b) {
            double most = 0;
            for (int c = 0; c < 3; ++c) most = std::max(most, stiff[3 * b + c]);
            for (int c = 0; c < 3; ++c)
                if (ptr[3 * b + c + 1] == 0) {
                    ptr[3 * b + c + 1] = 1;
                    stiff[3 * b + c] = -(most > 0 ? most : 1.0); // marked: not given
                }
        }
        std::partial_sum(ptr.begin(), ptr.end(), ptr.begin());
        std::vector<int32_t> col(ptr[m]);
        std::vector<double> val(ptr[m]);
        {
            std::vector<int64_t> next(ptr.begin(), ptr.end() - 1);
            for (int64_t j = 0; j < n; ++j) {
                const int32_t pj = place[j];
                for (int64_t k = start[j]; k < start[j + 1]; ++k) {
                    const int32_t pi = place[rows[k]];
                    col[next[pj]] = pi;
                    val[next[pj]++] = v[k];
                    if (pi != pj) {
                        col[next[pi]] = pj;
                        val[next[pi]++] = v[k];
                    }
                }
            }
            for (int64_t i = 0; i < m; ++i)
                if (next[i] == ptr[i]) { // nothing was put in it
                    col[ptr[i]] = int32_t(i);
                    val[ptr[i]] = -stiff[i];
                }
        }
        auto A = std::tie(m, ptr, col, val);
        s->A = std::make_shared<Matrix::matrix>(amgcl::adapter::block_matrix<Block>(A));

        AMG::params prm;
        prm.coarsening.aggr.eps_strong = 0;
        std::vector<double> x(xyz, xyz + m);
        prm.coarsening.nullspace.cols = amgcl::coarsening::rigid_body_modes(3, x, prm.coarsening.nullspace.B);
        s->P.reset(new AMG(A, prm));
        return s.release();
    } catch (const std::exception &e) {
        message(err, errsize, e.what());
    } catch (...) {
        message(err, errsize, "unknown error");
    }
    return nullptr;
}

extern "C" int amg_solve(void *handle, double *b, double tol, int maxiter, const int32_t *stop, int *iterations,
                         double *residual, char *err, int errsize) {
    System &s = *static_cast<System *>(handle);
    *iterations = 0;
    *residual = 0;
    try {
        omp_set_num_threads(s.threads);
        const int64_t m = s.m;
        std::vector<double> f(m, 0.0), x(m, 0.0), r, z(m), p(m, 0.0), q(m);
        for (int64_t i = 0; i < s.n; ++i) f[s.place[i]] = b[i];
        r = f;
        const double size = std::sqrt(dot(f, f));
        if (size == 0) return AMG_OK; // b is the solution
        if (!std::isfinite(size)) return AMG_BROKEN;
        double rho = 0, last = INFINITY;
        bool fresh = true; // the direction begins again
        for (int it = 0; it < maxiter; ++it) {
            if (__atomic_load_n(stop, __ATOMIC_RELAXED)) return AMG_STOPPED;
            s.P->apply(r, z);
            const double now = dot(r, z);
            if (!std::isfinite(now)) return AMG_BROKEN;
            if (now <= 0) return AMG_INDEFINITE;
            const double beta = fresh ? 0 : now / rho;
            fresh = false;
            rho = now;
#pragma omp parallel for
            for (int64_t i = 0; i < m; ++i) p[i] = z[i] + beta * p[i];
            amgcl::backend::spmv(1.0, *s.A, p, 0.0, q);
            const double curvature = dot(p, q);
            if (!std::isfinite(curvature)) return AMG_BROKEN;
            if (curvature <= 0) return AMG_INDEFINITE;
            const double alpha = rho / curvature;
#pragma omp parallel for
            for (int64_t i = 0; i < m; ++i) {
                x[i] += alpha * p[i];
                r[i] -= alpha * q[i];
            }
            *iterations = it + 1;
            *residual = std::sqrt(dot(r, r)) / size;
            if (*residual > tol) continue;
            // the residual carried along drifts from the true one in an ill-conditioned matrix
            amgcl::backend::residual(f, *s.A, x, r);
            *residual = std::sqrt(dot(r, r)) / size;
            if (*residual <= 2 * tol) {
                for (int64_t i = 0; i < s.n; ++i) b[i] = x[s.place[i]];
                return AMG_OK;
            }
            if (*residual > 0.5 * last) return AMG_SLOW; // it is at what double precision gives
            last = *residual;
            fresh = true;
        }
        return AMG_SLOW;
    } catch (const std::exception &e) {
        message(err, errsize, e.what());
    } catch (...) {
        message(err, errsize, "unknown error");
    }
    return AMG_FAILED;
}

extern "C" void amg_free(void *handle) { delete static_cast<System *>(handle); }
