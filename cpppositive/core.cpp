#include "core.hpp"

namespace core {
namespace {

// 单条记录允许的最大元素数（与同族任务规格一致）。
constexpr std::uint64_t kMaxCount = 256;

// 错误编号表（见 README 规格节）。
constexpr int kErrTooLong = 1;
constexpr int kErrChecksum = 2;
constexpr int kErrVersion = 3;
constexpr int kErrTrunc = 4;

// 版本对应的计数字段宽度（字节）；未知版本返回 0。
int width(unsigned ver) {
  switch (ver) {
    case 1:
      return 1;
    case 2:
      return 2;
    case 3:
      return 4;
    default:
      return 0;
  }
}

std::uint64_t read_be(const std::uint8_t* p, int w) {
  std::uint64_t v = 0;
  for (int k = 0; k < w; ++k) v = (v << 8) | p[k];
  return v;
}

std::uint32_t read_value(const std::uint8_t* p) {
  return static_cast<std::uint32_t>(p[0]) | (static_cast<std::uint32_t>(p[1]) << 8) |
         (static_cast<std::uint32_t>(p[2]) << 16) | (static_cast<std::uint32_t>(p[3]) << 24);
}

std::vector<int> g_errors;

}  // namespace

std::vector<double> parse(const std::uint8_t* data, std::size_t n) {
  std::vector<double> out;
  g_errors.clear();
  if (data == nullptr) return out;

  std::size_t i = 0;
  while (i < n) {
    const unsigned ver = data[i];
    const int w = width(ver);
    if (w == 0) {
      // 版本未知：长度无法确定，只跳过这个版本字节，后续记录照常解析。
      g_errors.push_back(kErrVersion);
      ++i;
      continue;
    }
    const std::size_t remaining = n - i;
    if (remaining < static_cast<std::size_t>(1 + w)) {
      g_errors.push_back(kErrTrunc);
      break;
    }
    const std::uint64_t cnt = read_be(data + i + 1, w);
    const std::uint64_t body = cnt * 4;
    const std::uint64_t total = 1 + static_cast<std::uint64_t>(w) + body + (ver == 3 ? 1 : 0);
    if (cnt > kMaxCount) {
      // 长度字段越界：长度本身仍可确定，跳过整条记录后继续解析。
      g_errors.push_back(kErrTooLong);
      if (static_cast<std::uint64_t>(remaining) < total) break;
      i += static_cast<std::size_t>(total);
      continue;
    }
    if (static_cast<std::uint64_t>(remaining) < total) {
      g_errors.push_back(kErrTrunc);
      break;
    }

    const std::uint8_t* payload = data + i + 1 + w;
    if (ver == 3) {
      std::uint8_t sum = 0;
      for (std::uint64_t k = 0; k < body; ++k) sum += payload[k];
      if (sum != payload[body]) {
        // 校验不符：长度已知，跳过整条记录后继续。
        g_errors.push_back(kErrChecksum);
        i += static_cast<std::size_t>(total);
        continue;
      }
    }

    std::uint64_t positives = 0;
    for (std::uint64_t k = 0; k < cnt; ++k) {
      if (read_value(payload + 4 * k) > 0) ++positives;
    }
    out.push_back(static_cast<double>(positives));
    i += static_cast<std::size_t>(total);
  }
  return out;
}

const std::vector<int>& errors() { return g_errors; }

}  // namespace core
